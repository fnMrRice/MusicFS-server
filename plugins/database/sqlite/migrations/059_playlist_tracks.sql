-- 单来源曲目可以手动指定自身；归入其他曲目后清除这项偏好。
ALTER TABLE music_sources ADD COLUMN single_manual_default INTEGER NOT NULL DEFAULT 0 CHECK(single_manual_default IN(0,1));
CREATE TRIGGER music_clear_single_default AFTER UPDATE OF track_id ON music_sources
WHEN OLD.track_id<>NEW.track_id AND OLD.single_manual_default=1 BEGIN
 UPDATE music_sources SET single_manual_default=0 WHERE id=NEW.id;
END;

-- 先冻结旧本地成员。相同平台曲目的不同账号出处共用一个曲库来源，原始平台快照保留各自编号。
CREATE TEMP TABLE migrated_local_remote AS
SELECT p.owner,p.id AS playlist,json_extract(b.value,'$.bindingId') AS binding,json_extract(e.value,'$.entryId') AS entry,
 json_extract(e.value,'$.source.remoteSourceId') AS remote
FROM personal_playlists p,json_each(p.document,'$.bindings') b,json_each(b.value,'$.entries') e
WHERE json_extract(b.value,'$.kind')='local' AND json_extract(e.value,'$.source.remoteSourceId') IS NOT NULL;
CREATE INDEX migrated_local_remote_binding ON migrated_local_remote(owner,playlist,binding,remote);

CREATE TEMP TABLE migrated_online_tracks AS
WITH referenced(owner,remote) AS (
 SELECT owner,remote FROM migrated_local_remote
 UNION
 SELECT p.owner,json_extract(e.value,'$.source.remoteSourceId') FROM personal_playlists p,json_each(p.document,'$.bindings') b
 JOIN remote_playlists r ON r.owner=p.owner AND r.id=json_extract(b.value,'$.targetId')
 JOIN remote_playlist_snapshots s ON s.playlist_id=r.id AND s.revision=r.revision,json_each(s.document,'$.entries') e
 WHERE json_extract(b.value,'$.kind')='remote'
), identities AS (
 SELECT DISTINCT r.owner,r.instance_id,r.external_id FROM referenced x JOIN remote_sources r ON r.owner=x.owner AND r.id=x.remote
), candidates AS (
 SELECT r.owner,r.instance_id,r.external_id,json_extract(r.document,'$._playlistMatch') AS meta,
 row_number() OVER (PARTITION BY r.owner,r.instance_id,r.external_id
 ORDER BY (nullif(json_extract(r.document,'$._playlistMatch.title'),'') IS NULL),r.id) AS n
 FROM identities x JOIN remote_sources r USING(owner,instance_id,external_id)
 WHERE NOT EXISTS(SELECT 1 FROM tracks t WHERE t.owner=r.owner AND t.provider=r.instance_id AND t.external_id=r.external_id)
)
SELECT owner,instance_id,external_id,meta,lower(hex(randomblob(16))) AS source,lower(hex(randomblob(16))) AS asset FROM candidates WHERE n=1;

-- 和平台入库时相同，建立在线来源以及无字节证据的资产，通过既有触发器投影到规范曲目。
INSERT INTO source_assets(id,owner,track_id,version,current,document,created_at)
SELECT asset,owner,source,'unversioned',1,CAST(json_object('assetId',asset,'sourceTrackId',source,'version','unversioned',
 'evidenceVersion',1,'current',json('true'),'bitrateMode','unknown','hashStatus','unknown','evidence',json_array()) AS BLOB),
 strftime('%Y-%m-%dT%H:%M:%fZ','now') FROM migrated_online_tracks;
INSERT INTO tracks(id,owner,provider,external_id,root_id,path,version,asset_id,mime,size,document)
SELECT n.source,n.owner,n.instance_id,n.external_id,'online-audio','','unversioned',n.asset,'',0,
 CAST(json_set(coalesce(n.meta,'{}'),'$.sourceTrackId',n.source,'$.providerInstanceId',n.instance_id,
 '$.title',coalesce(nullif(json_extract(n.meta,'$.title'),''),n.external_id),
 '$.displayName',coalesce(nullif(json_extract(n.meta,'$.title'),''),n.external_id),
 '$.assetId',n.asset,'$.asset',json(a.document),'$.availability',
 CASE WHEN nullif(json_extract(n.meta,'$.title'),'') IS NULL THEN 'missing' ELSE 'available' END) AS BLOB)
FROM migrated_online_tracks n JOIN source_assets a ON a.id=n.asset;
UPDATE library_revision SET revision=revision+1 WHERE EXISTS(SELECT 1 FROM migrated_online_tracks);

-- 只有命中过去本地成员的路径才把平台隐藏锚点改为曲目。平台绑定仍保留独立的出现及隐藏范围。
CREATE TEMP TABLE migrated_remote_hides AS
WITH RECURSIVE paths(id,owner,playlist,remote,path,scope,entry,depth) AS (
 SELECT id,owner,playlist_id,json_extract(document,'$.Rule.source.remoteSourceId'),json_extract(document,'$.Rule.bindingPath'),
 json_extract(document,'$.Rule.scope'),json_extract(document,'$.Rule.entryId'),0 FROM playlist_hidden_rules
 WHERE json_extract(document,'$.Rule.source.remoteSourceId') IS NOT NULL AND json_extract(document,'$.Rule.scope')<>'allSources'
 UNION
 SELECT w.id,w.owner,json_extract(b.value,'$.targetId'),w.remote,w.path,w.scope,w.entry,w.depth+1
 FROM paths w JOIN personal_playlists p ON p.owner=w.owner AND p.id=w.playlist,json_each(p.document,'$.bindings') b
 WHERE json_extract(b.value,'$.kind')='playlist' AND w.depth<16 AND
 (json_extract(b.value,'$.bindingId')=json_extract(w.path,'$['||w.depth||']') OR (w.scope='binding' AND w.depth>=json_array_length(w.path)))
)
SELECT DISTINCT w.id FROM paths w JOIN migrated_local_remote e ON e.owner=w.owner AND e.playlist=w.playlist AND e.remote=w.remote
WHERE (e.binding=json_extract(w.path,'$['||w.depth||']') OR (w.scope='binding' AND w.depth>=json_array_length(w.path)))
 AND w.depth+1>=json_array_length(w.path) AND (w.scope='binding' OR e.entry=w.entry)
UNION SELECT id FROM playlist_hidden_rules WHERE json_extract(document,'$.Rule.scope')='allSources'
 AND json_extract(document,'$.Rule.source.remoteSourceId') IS NOT NULL;

INSERT INTO music_playlist_entries(owner,playlist_id,binding_id,entry_id,track_id,position,created_at,updated_at)
SELECT p.owner,p.id,json_extract(b.value,'$.bindingId'),json_extract(e.value,'$.entryId'),s.track_id,e.key,
 coalesce(json_extract(p.document,'$.createdAt'),s.created_at),coalesce(json_extract(p.document,'$.updatedAt'),s.updated_at)
FROM personal_playlists p,json_each(p.document,'$.bindings') b,json_each(b.value,'$.entries') e
LEFT JOIN remote_sources r ON r.owner=p.owner AND r.id=json_extract(e.value,'$.source.remoteSourceId')
LEFT JOIN tracks t ON t.owner=r.owner AND t.provider=r.instance_id AND t.external_id=r.external_id
JOIN music_sources s ON s.owner=p.owner AND s.id=coalesce(t.id,json_extract(e.value,'$.source.sourceTrackId'))
WHERE json_extract(b.value,'$.kind')='local' ON CONFLICT DO NOTHING;

INSERT INTO personal_collection_revisions(owner,kind,revision)
SELECT DISTINCT owner,'favorites',1 FROM music_playlist_entries WHERE playlist_id='favorites' AND binding_id='' AND forced_source_id IS NOT NULL
ON CONFLICT(owner,kind) DO UPDATE SET revision=personal_collection_revisions.revision+1;

-- 保留条目编号、原位置及加入时间，最近播放继续记录实际来源。
UPDATE music_playlist_entries SET forced_source_id=NULL,source_contribution=0
WHERE forced_source_id IS NOT NULL AND (binding_id<>'' OR playlist_id='favorites');

WITH bindings AS (
 SELECT p.id,b.key AS pos,CASE WHEN json_extract(b.value,'$.kind')='local' THEN
 json_set(b.value,'$.entries',json((SELECT json_group_array(json(CASE WHEN m.track_id IS NULL THEN e.value
 ELSE json_set(e.value,'$.source',json_object('trackId',m.track_id,'sourceTrackId',NULL,'remoteSourceId',NULL)) END) ORDER BY e.key)
 FROM json_each(b.value,'$.entries') e LEFT JOIN music_playlist_entries m ON m.playlist_id=p.id AND m.owner=p.owner
 AND m.binding_id=json_extract(b.value,'$.bindingId') AND m.entry_id=json_extract(e.value,'$.entryId') WHERE e.type='object'))) ELSE b.value END AS binding
 FROM personal_playlists p,json_each(p.document,'$.bindings') b
), rules AS MATERIALIZED (
 SELECT id,json_group_array(json(binding) ORDER BY pos) AS bindings FROM bindings GROUP BY id
)
UPDATE personal_playlists AS p SET rule_revision=rule_revision+1,
 document=CAST(json_set(p.document,'$.bindings',json(r.bindings),'$.ruleRevision',p.rule_revision+1,'$.stale',json('true')) AS BLOB)
FROM rules r WHERE r.id=p.id AND (json_extract(p.document,'$.bindings')<>r.bindings OR EXISTS(
 SELECT 1 FROM personal_playlist_snapshots s,json_each(s.document,'$.entries') e WHERE s.playlist_id=p.id AND s.revision=p.snapshot_revision
 AND coalesce(json_extract(e.value,'$.source.remoteSourceId'),json_extract(e.value,'$.source.sourceTrackId'),json_extract(e.value,'$.source.forcedSourceTrackId')) IS NOT NULL));

-- 将隐藏锚点和已确认范围转换为同一曲目身份。
CREATE TEMP TABLE migrated_hidden_documents AS
WITH refs AS (
 SELECT h.id,-1 AS pos,json_extract(h.document,'$.Rule.source') AS ref,h.owner FROM playlist_hidden_rules h
 UNION ALL SELECT h.id,a.key,a.value,h.owner FROM playlist_hidden_rules h,json_each(h.document,'$.Allowed') a
), mapped AS (
 SELECT refs.id,pos,coalesce(json_extract(ref,'$.trackId'),s.track_id,rs.track_id) AS track,ref
 FROM refs LEFT JOIN music_sources s ON s.owner=refs.owner AND s.id=json_extract(ref,'$.sourceTrackId')
 LEFT JOIN migrated_remote_hides h ON h.id=refs.id
 LEFT JOIN remote_sources r ON h.id IS NOT NULL AND r.owner=refs.owner AND r.id=json_extract(ref,'$.remoteSourceId')
 LEFT JOIN tracks t ON t.owner=r.owner AND t.provider=r.instance_id AND t.external_id=r.external_id
 LEFT JOIN music_sources rs ON rs.owner=t.owner AND rs.id=t.id
), normalized AS MATERIALIZED (
 SELECT id,pos,track IS NOT NULL AND coalesce(json_extract(ref,'$.sourceTrackId'),json_extract(ref,'$.remoteSourceId'),
 json_extract(ref,'$.forcedSourceTrackId')) IS NOT NULL AS changed,
 CASE WHEN track IS NULL THEN ref ELSE json_object('trackId',track,'sourceTrackId',NULL,'remoteSourceId',NULL) END AS ref FROM mapped
)
SELECT h.id,h.playlist_id,CAST(json_set(h.document,'$.Rule.source',
 json((SELECT ref FROM normalized WHERE id=h.id AND pos=-1)),'$.Allowed',
 json((SELECT json_group_array(json(ref) ORDER BY pos) FROM normalized WHERE id=h.id AND pos>=0))) AS BLOB) AS document
FROM playlist_hidden_rules h WHERE h.id IN (SELECT id FROM normalized WHERE changed);

UPDATE playlist_hidden_rules AS h SET document=m.document FROM migrated_hidden_documents m WHERE h.id=m.id;
UPDATE personal_playlists SET hide_revision=hide_revision+1,
 document=CAST(json_set(document,'$.hideRevision',hide_revision+1,'$.stale',json('true')) AS BLOB)
WHERE id IN (SELECT playlist_id FROM migrated_hidden_documents);

DROP TABLE migrated_hidden_documents;
DROP TABLE migrated_remote_hides;
DROP TABLE migrated_online_tracks;
DROP TABLE migrated_local_remote;
