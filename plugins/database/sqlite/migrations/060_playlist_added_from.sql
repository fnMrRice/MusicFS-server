-- 本地添加时保存待投递的出处。上游已经存在或加入时间未知的成员没有归因记录。
ALTER TABLE playlist_link_additions ADD COLUMN added_from TEXT CHECK(added_from IS NULL OR json_valid(added_from));
CREATE TABLE playlist_remote_added_from (
    owner TEXT NOT NULL, instance_id TEXT NOT NULL, account_id TEXT NOT NULL, external_id TEXT NOT NULL,
    track_id TEXT NOT NULL, added_at_ms INTEGER NOT NULL CHECK(added_at_ms>0), added_from TEXT NOT NULL CHECK(json_valid(added_from)),
    PRIMARY KEY(owner,instance_id,account_id,external_id,track_id,added_at_ms)
);
