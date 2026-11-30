-- 单来源曲目可以手动指定自身；归入其他曲目后清除这项偏好。
ALTER TABLE music_sources ADD COLUMN single_manual_default INTEGER NOT NULL DEFAULT 0 CHECK(single_manual_default IN(0,1));
CREATE FUNCTION music_clear_single_default_fn() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF OLD.track_id<>NEW.track_id THEN NEW.single_manual_default:=0; END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER music_clear_single_default BEFORE UPDATE OF track_id ON music_sources
FOR EACH ROW EXECUTE FUNCTION music_clear_single_default_fn();

-- 先冻结旧本地成员。相同平台曲目的不同账号出处共用一个曲库来源，原始平台快照保留各自编号。
CREATE TEMP TABLE migrated_local_remote AS
SELECT p.owner,p.id AS playlist,b->>'bindingId' AS binding,e->>'entryId' AS entry,e->'source'->>'remoteSourceId' AS remote
FROM personal_playlists p CROSS JOIN LATERAL jsonb_array_elements(p.document::jsonb->'bindings') b
CROSS JOIN LATERAL jsonb_array_elements(nullif(b->'entries','null'::jsonb)) e
WHERE b->>'kind'='local' AND e->'source'->>'remoteSourceId' IS NOT NULL;
CREATE INDEX migrated_local_remote_binding ON migrated_local_remote(owner,playlist,binding,remote);

CREATE TEMP TABLE migrated_online_tracks AS
WITH referenced(owner,remote) AS (
 SELECT owner,remote FROM migrated_local_remote
 UNION
 SELECT p.owner,e->'source'->>'remoteSourceId' FROM personal_playlists p
 CROSS JOIN LATERAL jsonb_array_elements(p.document::jsonb->'bindings') b
 JOIN remote_playlists r ON r.owner=p.owner AND r.id=b->>'targetId'
 JOIN remote_playlist_snapshots s ON s.playlist_id=r.id AND s.revision=r.revision
 CROSS JOIN LATERAL jsonb_array_elements(s.document::jsonb->'entries') e WHERE b->>'kind'='remote'
), identities AS (
 SELECT DISTINCT r.owner,r.instance_id,r.external_id FROM referenced x JOIN remote_sources r ON r.owner=x.owner AND r.id=x.remote
), candidates AS (
 SELECT DISTINCT ON (r.owner,r.instance_id,r.external_id) r.owner,r.instance_id,r.external_id,r.document::jsonb->'_playlistMatch' AS meta
 FROM identities x JOIN remote_sources r USING(owner,instance_id,external_id)
 WHERE NOT EXISTS(SELECT 1 FROM tracks t WHERE t.owner=r.owner AND t.provider=r.instance_id AND t.external_id=r.external_id)
 ORDER BY r.owner,r.instance_id,r.external_id,(nullif(r.document::jsonb->'_playlistMatch'->>'title','') IS NULL),r.id
)
SELECT *,replace(gen_random_uuid()::text,'-','') AS source,replace(gen_random_uuid()::text,'-','') AS asset FROM candidates;

-- 和平台入库时相同，建立在线来源以及无字节证据的资产，通过既有触发器投影到规范曲目。
INSERT INTO source_assets(id,owner,track_id,version,current,document,created_at)
SELECT asset,owner,source,'unversioned',1,jsonb_build_object('assetId',asset,'sourceTrackId',source,'version','unversioned',
 'evidenceVersion',1,'current',true,'bitrateMode','unknown','hashStatus','unknown','evidence','[]'::jsonb)::text,
 musicfs_timestamp() FROM migrated_online_tracks;
INSERT INTO tracks(id,owner,provider,external_id,root_id,path,version,asset_id,mime,size,document)
SELECT n.source,n.owner,n.instance_id,n.external_id,'online-audio','','unversioned',n.asset,'',0,
 (coalesce(n.meta,'{}'::jsonb)||jsonb_build_object('sourceTrackId',n.source,'providerInstanceId',n.instance_id,
 'title',coalesce(nullif(n.meta->>'title',''),n.external_id),'displayName',coalesce(nullif(n.meta->>'title',''),n.external_id),
 'assetId',n.asset,'asset',a.document::jsonb,'availability',CASE WHEN nullif(n.meta->>'title','') IS NULL THEN 'missing' ELSE 'available' END))::text
FROM migrated_online_tracks n JOIN source_assets a ON a.id=n.asset;
UPDATE library_revision SET revision=revision+1 WHERE EXISTS(SELECT 1 FROM migrated_online_tracks);

-- 只有命中过去本地成员的路径才把平台隐藏锚点改为曲目。平台绑定仍保留独立的出现及隐藏范围。
CREATE TEMP TABLE migrated_remote_hides AS
WITH RECURSIVE paths(id,owner,playlist,remote,path,scope,entry,depth) AS (
 SELECT id,owner,playlist_id,document::jsonb->'Rule'->'source'->>'remoteSourceId',document::jsonb->'Rule'->'bindingPath',
 document::jsonb->'Rule'->>'scope',document::jsonb->'Rule'->>'entryId',0 FROM playlist_hidden_rules
 WHERE document::jsonb->'Rule'->'source'->>'remoteSourceId' IS NOT NULL AND document::jsonb->'Rule'->>'scope'<>'allSources'
 UNION
 SELECT w.id,w.owner,b->>'targetId',w.remote,w.path,w.scope,w.entry,w.depth+1 FROM paths w
 JOIN personal_playlists p ON p.owner=w.owner AND p.id=w.playlist CROSS JOIN LATERAL jsonb_array_elements(p.document::jsonb->'bindings') b
 WHERE b->>'kind'='playlist' AND w.depth<16 AND
 (b->>'bindingId'=w.path->>w.depth OR (w.scope='binding' AND w.depth>=jsonb_array_length(w.path)))
)
SELECT DISTINCT w.id FROM paths w JOIN migrated_local_remote e ON e.owner=w.owner AND e.playlist=w.playlist AND e.remote=w.remote
WHERE (e.binding=w.path->>w.depth OR (w.scope='binding' AND w.depth>=jsonb_array_length(w.path))) AND w.depth+1>=jsonb_array_length(w.path)
 AND (w.scope='binding' OR e.entry=w.entry)
UNION SELECT id FROM playlist_hidden_rules WHERE document::jsonb->'Rule'->>'scope'='allSources'
 AND document::jsonb->'Rule'->'source'->>'remoteSourceId' IS NOT NULL;

INSERT INTO music_playlist_entries(owner,playlist_id,binding_id,entry_id,track_id,position,created_at,updated_at)
SELECT p.owner,p.id,b->>'bindingId',e->>'entryId',s.track_id,pos-1,coalesce(p.document::jsonb->>'createdAt',s.created_at),
 coalesce(p.document::jsonb->>'updatedAt',s.updated_at) FROM personal_playlists p CROSS JOIN LATERAL jsonb_array_elements(p.document::jsonb->'bindings') b
CROSS JOIN LATERAL jsonb_array_elements(nullif(b->'entries','null'::jsonb)) WITH ORDINALITY AS entries(e,pos)
LEFT JOIN remote_sources r ON r.owner=p.owner AND r.id=e->'source'->>'remoteSourceId'
LEFT JOIN tracks t ON t.owner=r.owner AND t.provider=r.instance_id AND t.external_id=r.external_id
JOIN music_sources s ON s.owner=p.owner AND s.id=coalesce(t.id,e->'source'->>'sourceTrackId')
WHERE b->>'kind'='local' ON CONFLICT DO NOTHING;

INSERT INTO personal_collection_revisions(owner,kind,revision)
SELECT DISTINCT owner,'favorites',1 FROM music_playlist_entries WHERE playlist_id='favorites' AND binding_id='' AND forced_source_id IS NOT NULL
ON CONFLICT(owner,kind) DO UPDATE SET revision=personal_collection_revisions.revision+1;

-- 保留条目编号、原位置及加入时间，最近播放继续记录实际来源。
UPDATE music_playlist_entries SET forced_source_id=NULL,source_contribution=0
WHERE forced_source_id IS NOT NULL AND (binding_id<>'' OR playlist_id='favorites');

WITH bindings AS (
 SELECT p.id,pos,CASE WHEN b->>'kind'='local' THEN jsonb_set(b,'{entries}',coalesce((
 SELECT jsonb_agg(CASE WHEN m.track_id IS NULL THEN e ELSE jsonb_set(e,'{source}',
 jsonb_build_object('trackId',m.track_id,'sourceTrackId',NULL,'remoteSourceId',NULL)) END ORDER BY n)
 FROM jsonb_array_elements(nullif(b->'entries','null'::jsonb)) WITH ORDINALITY es(e,n)
 LEFT JOIN music_playlist_entries m ON m.playlist_id=p.id AND m.owner=p.owner AND m.binding_id=b->>'bindingId' AND m.entry_id=e->>'entryId'
 ),'[]'::jsonb)) ELSE b END AS binding FROM personal_playlists p
 CROSS JOIN LATERAL jsonb_array_elements(p.document::jsonb->'bindings') WITH ORDINALITY bs(b,pos)
), rules AS (SELECT id,jsonb_agg(binding ORDER BY pos) AS bindings FROM bindings GROUP BY id)
UPDATE personal_playlists p SET rule_revision=rule_revision+1,
 document=(p.document::jsonb || jsonb_build_object('bindings',r.bindings,'ruleRevision',p.rule_revision+1,'stale',true))::text
FROM rules r WHERE r.id=p.id AND (p.document::jsonb->'bindings'<>r.bindings OR EXISTS(
 SELECT 1 FROM personal_playlist_snapshots s CROSS JOIN LATERAL jsonb_array_elements(s.document::jsonb->'entries') e
 WHERE s.playlist_id=p.id AND s.revision=p.snapshot_revision
 AND coalesce(e->'source'->>'remoteSourceId',e->'source'->>'sourceTrackId',e->'source'->>'forcedSourceTrackId') IS NOT NULL));

CREATE TEMP TABLE migrated_hidden_documents AS
WITH refs AS (
 SELECT h.id,0 AS pos,h.document::jsonb->'Rule'->'source' AS ref,h.owner FROM playlist_hidden_rules h
 UNION ALL SELECT h.id,pos,ref,h.owner FROM playlist_hidden_rules h
 CROSS JOIN LATERAL jsonb_array_elements(nullif(h.document::jsonb->'Allowed','null'::jsonb)) WITH ORDINALITY a(ref,pos)
), mapped AS (
 SELECT refs.id,pos,coalesce(ref->>'trackId',s.track_id,rs.track_id) AS track,ref FROM refs
 LEFT JOIN music_sources s ON s.owner=refs.owner AND s.id=ref->>'sourceTrackId'
 LEFT JOIN migrated_remote_hides h ON h.id=refs.id
 LEFT JOIN remote_sources r ON h.id IS NOT NULL AND r.owner=refs.owner AND r.id=ref->>'remoteSourceId'
 LEFT JOIN tracks t ON t.owner=r.owner AND t.provider=r.instance_id AND t.external_id=r.external_id
 LEFT JOIN music_sources rs ON rs.owner=t.owner AND rs.id=t.id
), normalized AS (
 SELECT id,pos,track IS NOT NULL AND coalesce(ref->>'sourceTrackId',ref->>'remoteSourceId',ref->>'forcedSourceTrackId') IS NOT NULL AS changed,
 CASE WHEN track IS NULL THEN ref ELSE jsonb_build_object('trackId',track,'sourceTrackId',NULL,'remoteSourceId',NULL) END AS ref FROM mapped
)
SELECT h.id,h.playlist_id,jsonb_set(jsonb_set(h.document::jsonb,'{Rule,source}',
 (SELECT ref FROM normalized WHERE id=h.id AND pos=0)),'{Allowed}',coalesce((
 SELECT jsonb_agg(ref ORDER BY pos) FROM normalized WHERE id=h.id AND pos>0),'[]'::jsonb))::text AS document
FROM playlist_hidden_rules h WHERE h.id IN (SELECT id FROM normalized WHERE changed);

UPDATE playlist_hidden_rules h SET document=m.document FROM migrated_hidden_documents m WHERE h.id=m.id;
UPDATE personal_playlists SET hide_revision=hide_revision+1,
 document=(document::jsonb || jsonb_build_object('hideRevision',hide_revision+1,'stale',true))::text
WHERE id IN (SELECT playlist_id FROM migrated_hidden_documents);

DROP TABLE migrated_hidden_documents;
DROP TABLE migrated_remote_hides;
DROP TABLE migrated_online_tracks;
DROP TABLE migrated_local_remote;
