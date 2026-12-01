ALTER TABLE works ADD COLUMN deleted INTEGER NOT NULL DEFAULT 0 CHECK(deleted IN (0,1));
CREATE INDEX works_deleted ON works(owner,id) WHERE deleted=1;
ALTER TABLE tracks ADD COLUMN ignored INTEGER NOT NULL DEFAULT 0 CHECK(ignored IN (0,1));
