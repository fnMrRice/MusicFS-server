-- 控制意图与执行状态分开保存，保留已移除记录的幂等键和分页游标。
ALTER TABLE jobs ADD COLUMN queue_control TEXT NOT NULL DEFAULT '' CHECK(queue_control IN ('','pause','deleted'));
ALTER TABLE library_operations ADD COLUMN queue_control TEXT NOT NULL DEFAULT '' CHECK(queue_control IN ('','pause','cancel','deleted'));
ALTER TABLE library_operations ADD COLUMN album_plan TEXT;
