-- 用连续存在的修订区间还原每个成员最近一次加入歌单的修订和原位置。
WITH occurrences AS (
  SELECT playlist_id, revision, CAST(j.key AS INTEGER) AS pos, json_extract(j.value,'$.entryId') AS id,
         j.value AS entry, nullif(json_extract(CAST(document AS TEXT),'$.createdAt'),'0001-01-01T00:00:00Z') AS published
  FROM personal_playlist_snapshots, json_each(CAST(document AS TEXT),'$.entries') j
), spans AS (
  SELECT *, revision-row_number() OVER (PARTITION BY playlist_id,id ORDER BY revision) AS span
  FROM occurrences
), additions AS (
  SELECT *, min(revision) OVER membership AS added_revision, first_value(pos) OVER membership AS added_pos,
         first_value(published) OVER membership AS added_at
  FROM spans WINDOW membership AS (PARTITION BY playlist_id,id,span ORDER BY revision)
), orders AS MATERIALIZED (
  SELECT playlist_id,revision,json_group_array(pos ORDER BY added_revision DESC,added_pos DESC) AS positions,
         json_group_array(json_patch(entry,json_object('addedAt',added_at)) ORDER BY pos) AS entries
  FROM additions GROUP BY playlist_id,revision
)
UPDATE personal_playlist_snapshots AS s
SET document=CAST(json_set(CAST(s.document AS TEXT),'$.addedOrder',json(o.positions),'$.entries',json(o.entries)) AS BLOB)
FROM orders o WHERE o.playlist_id=s.playlist_id AND o.revision=s.revision;

UPDATE personal_playlist_snapshots
SET document=CAST(json_set(CAST(document AS TEXT),'$.addedOrder',json_array()) AS BLOB)
WHERE json_array_length(CAST(document AS TEXT),'$.entries')=0;
