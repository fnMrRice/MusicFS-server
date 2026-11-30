-- 用连续存在的修订区间还原每个成员最近一次加入歌单的修订和原位置。
WITH occurrences AS (
  SELECT playlist_id,revision,j.ordinality-1 AS pos,j.entry->>'entryId' AS id,j.entry,
         nullif(document::jsonb->>'createdAt','0001-01-01T00:00:00Z') AS published
  FROM personal_playlist_snapshots, jsonb_array_elements(document::jsonb->'entries') WITH ORDINALITY AS j(entry,ordinality)
), spans AS (
  SELECT *, revision-row_number() OVER (PARTITION BY playlist_id,id ORDER BY revision) AS span
  FROM occurrences
), additions AS (
  SELECT *, min(revision) OVER membership AS added_revision, first_value(pos) OVER membership AS added_pos,
         first_value(published) OVER membership AS added_at
  FROM spans WINDOW membership AS (PARTITION BY playlist_id,id,span ORDER BY revision)
), orders AS (
  SELECT playlist_id,revision,jsonb_agg(pos ORDER BY added_revision DESC,added_pos DESC) AS positions,
         jsonb_agg((entry || jsonb_strip_nulls(jsonb_build_object('addedAt',added_at))) ORDER BY pos) AS entries
  FROM additions GROUP BY playlist_id,revision
)
UPDATE personal_playlist_snapshots s
SET document=(s.document::jsonb || jsonb_build_object('addedOrder',o.positions,'entries',o.entries))::text
FROM orders o WHERE o.playlist_id=s.playlist_id AND o.revision=s.revision;

UPDATE personal_playlist_snapshots
SET document=jsonb_set(document::jsonb,'{addedOrder}','[]'::jsonb)::text
WHERE jsonb_array_length(document::jsonb->'entries')=0;
