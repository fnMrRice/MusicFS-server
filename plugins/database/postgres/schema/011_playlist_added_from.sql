-- 凭据按实际返回的远端成员时间关联，只为 MusicFS 已确认的新成员保留出处。
ALTER TABLE playlist_link_additions ADD COLUMN added_from TEXT CHECK(added_from IS NULL OR musicfs_json_valid(added_from));
CREATE TABLE playlist_remote_added_from (
    owner TEXT COLLATE "C" NOT NULL, instance_id TEXT COLLATE "C" NOT NULL, account_id TEXT COLLATE "C" NOT NULL, external_id TEXT COLLATE "C" NOT NULL,
    track_id TEXT COLLATE "C" NOT NULL, added_at_ms BIGINT NOT NULL CHECK(added_at_ms>0), added_from TEXT NOT NULL CHECK(musicfs_json_valid(added_from)),
    PRIMARY KEY(owner,instance_id,account_id,external_id,track_id,added_at_ms)
);
