-- migration: 001_initial.sql
-- 共享仓储使用的 JSON 路径只包含对象字段及非负数组下标。
CREATE FUNCTION musicfs_json_path(path text) RETURNS text[]
LANGUAGE sql IMMUTABLE STRICT PARALLEL SAFE AS $$
  SELECT CASE WHEN path = '$' THEN ARRAY[]::text[]
    ELSE string_to_array(substr(regexp_replace(path, '\[([0-9]+)\]', '.\1', 'g'), 3), '.') END
$$;

CREATE FUNCTION musicfs_json_text(doc text, path text) RETURNS text
LANGUAGE sql IMMUTABLE STRICT PARALLEL SAFE AS $$
  SELECT CASE v WHEN 'true'::jsonb THEN '1' WHEN 'false'::jsonb THEN '0' ELSE v #>> '{}' END
  FROM (SELECT doc::jsonb #> musicfs_json_path(path) AS v) input
$$;

CREATE FUNCTION musicfs_json_valid(doc text) RETURNS boolean
LANGUAGE plpgsql IMMUTABLE STRICT PARALLEL SAFE AS $$
BEGIN
  PERFORM doc::jsonb;
  RETURN true;
EXCEPTION WHEN data_exception THEN RETURN false;
END
$$;

CREATE FUNCTION musicfs_json_type(doc text, path text DEFAULT '$') RETURNS text
LANGUAGE sql IMMUTABLE STRICT PARALLEL SAFE AS $$
  SELECT CASE jsonb_typeof(v)
    WHEN 'number' THEN CASE WHEN v::text ~ '^-?[0-9]+$' THEN 'integer' ELSE 'real' END
    WHEN 'string' THEN 'text' WHEN 'boolean' THEN v::text ELSE jsonb_typeof(v) END
  FROM (SELECT doc::jsonb #> musicfs_json_path(path) AS v) input
$$;

CREATE FUNCTION musicfs_json_array_length(doc text) RETURNS bigint
LANGUAGE sql IMMUTABLE STRICT PARALLEL SAFE AS $$
  SELECT CASE WHEN jsonb_typeof(doc::jsonb)='array' THEN jsonb_array_length(doc::jsonb) ELSE 0 END
$$;

-- 数组保留原下标。业务查询读取对象的值时只按键排序，用同一数值列表示键的排序位置。
CREATE FUNCTION musicfs_json_each(doc text, path text DEFAULT '$') RETURNS TABLE(key bigint, value text)
LANGUAGE sql IMMUTABLE STRICT PARALLEL SAFE AS $$
  WITH input AS (SELECT doc::jsonb #> musicfs_json_path(path) AS data)
  SELECT a.ordinality-1, a.item #>> '{}' FROM input
    CROSS JOIN LATERAL jsonb_array_elements(CASE jsonb_typeof(data) WHEN 'array' THEN data END)
      WITH ORDINALITY AS a(item, ordinality)
  UNION ALL
  SELECT row_number() OVER (ORDER BY obj.key COLLATE "C")-1, obj.value #>> '{}' FROM input
    CROSS JOIN LATERAL jsonb_each(CASE jsonb_typeof(data) WHEN 'object' THEN data END) obj
  UNION ALL
  SELECT NULL::bigint, data #>> '{}' FROM input WHERE jsonb_typeof(data) NOT IN ('array','object')
$$;

-- 缺失的父对象需要逐级建立，这与作品首次写入刮削字段时的 JSON 更新语义一致。
CREATE FUNCTION musicfs_json_set(doc text, path text, value jsonb) RETURNS text
LANGUAGE plpgsql IMMUTABLE PARALLEL SAFE AS $$
DECLARE
  result jsonb := doc::jsonb;
  keys text[] := musicfs_json_path(path);
  prefix text[];
  i integer;
BEGIN
  FOR i IN 1..cardinality(keys)-1 LOOP
    prefix := keys[1:i];
    IF result #> prefix IS NULL THEN
      result := jsonb_set(result, prefix, '{}'::jsonb);
    END IF;
  END LOOP;
  RETURN jsonb_set(result, keys, coalesce(value, 'null'::jsonb))::text;
END
$$;

-- 作品元数据按 JSON Merge Patch 逐字段合并，null 表示移除对象字段。
CREATE FUNCTION musicfs_json_patch(doc jsonb, patch jsonb) RETURNS jsonb
LANGUAGE plpgsql IMMUTABLE STRICT PARALLEL SAFE AS $$
DECLARE
  result jsonb := CASE WHEN jsonb_typeof(doc)='object' THEN doc ELSE '{}'::jsonb END;
  field record;
BEGIN
  IF jsonb_typeof(patch) <> 'object' THEN RETURN patch; END IF;
  FOR field IN SELECT * FROM jsonb_each(patch) LOOP
    IF field.value = 'null'::jsonb THEN
      result := result - field.key;
    ELSE
      result := jsonb_set(result, ARRAY[field.key],
        musicfs_json_patch(coalesce(result -> field.key, 'null'::jsonb), field.value));
    END IF;
  END LOOP;
  RETURN result;
END
$$;

CREATE FUNCTION musicfs_julianday(value text) RETURNS double precision
LANGUAGE sql STABLE STRICT PARALLEL SAFE AS $$
  SELECT extract(epoch FROM (CASE WHEN value='now' THEN statement_timestamp() ELSE value::timestamptz END))::double precision / 86400 + 2440587.5
$$;
-- 元数据快照以 UTC 毫秒文本保存，保持排序和导出格式一致。
CREATE FUNCTION musicfs_timestamp() RETURNS text
LANGUAGE sql VOLATILE AS $$
    SELECT to_char(clock_timestamp() AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS.MS"Z"')
$$;

-- 部分任务和观测记录允许携带非 JSON 文本。有条件的 JSON 查询跳过这些值。
CREATE FUNCTION musicfs_parse_json(value text) RETURNS jsonb
LANGUAGE plpgsql IMMUTABLE STRICT PARALLEL SAFE AS $$
BEGIN
    RETURN value::jsonb;
EXCEPTION WHEN data_exception THEN
    RETURN NULL;
END;
$$;

CREATE FUNCTION musicfs_observation_metadata(document text) RETURNS jsonb
LANGUAGE sql IMMUTABLE STRICT PARALLEL SAFE AS $$
    SELECT jsonb_object_agg(key,value) FILTER (WHERE key IN ('title','displayName','artists','album','genre','year'))
    FROM jsonb_each(CASE WHEN jsonb_typeof(musicfs_parse_json(document))='object'
                       THEN musicfs_parse_json(document) ELSE '{}'::jsonb END)
$$;
-- 业务文本按 UTF-8 字节比较，数据库的默认区域设置不会改变身份匹配、排序和分页边界。
CREATE TABLE users (
    id TEXT COLLATE "C" PRIMARY KEY,
    role TEXT COLLATE "C" NOT NULL
);

CREATE TABLE auth_sessions (
    id TEXT COLLATE "C" PRIMARY KEY,
    user_id TEXT COLLATE "C" NOT NULL REFERENCES users(id),
    csrf TEXT COLLATE "C" NOT NULL,
    expires_at TEXT COLLATE "C" NOT NULL
);

CREATE TABLE jobs (
    id TEXT COLLATE "C" PRIMARY KEY,
    owner TEXT COLLATE "C" NOT NULL,
    target TEXT COLLATE "C" NOT NULL,
    kind TEXT COLLATE "C" NOT NULL,
    generation BIGINT NOT NULL,
    state TEXT COLLATE "C" NOT NULL,
    observed BIGINT NOT NULL DEFAULT 0,
    complete BIGINT NOT NULL DEFAULT 0,
    error TEXT COLLATE "C",
    created_at TEXT COLLATE "C" NOT NULL,
    updated_at TEXT COLLATE "C" NOT NULL,
    last_success_at TEXT COLLATE "C",
    plan TEXT COLLATE "C" NOT NULL,
    plan_digest TEXT COLLATE "C" NOT NULL,
    attempt_count BIGINT NOT NULL DEFAULT 0 CHECK(attempt_count>=0 AND attempt_count<=3),
    max_attempts BIGINT NOT NULL DEFAULT 3 CHECK(max_attempts=3),
    next_attempt_at TEXT COLLATE "C",
    last_attempt_at TEXT COLLATE "C"
);

CREATE TABLE idempotency (
    owner TEXT COLLATE "C" NOT NULL,
    route TEXT COLLATE "C" NOT NULL,
    key TEXT COLLATE "C" NOT NULL,
    digest TEXT COLLATE "C" NOT NULL,
    result TEXT COLLATE "C" NOT NULL,
    expires_at TEXT COLLATE "C" NOT NULL,
    PRIMARY KEY(owner,route,key)
);

CREATE TABLE library_revision (
    singleton BIGINT PRIMARY KEY CHECK(singleton=1),
    revision BIGINT NOT NULL
);

CREATE TABLE tracks (
    id TEXT COLLATE "C" PRIMARY KEY,
    owner TEXT COLLATE "C" NOT NULL,
    provider TEXT COLLATE "C" NOT NULL,
    external_id TEXT COLLATE "C" NOT NULL,
    root_id TEXT COLLATE "C" NOT NULL,
    path TEXT COLLATE "C" NOT NULL,
    version TEXT COLLATE "C" NOT NULL,
    asset_id TEXT COLLATE "C" NOT NULL,
    mime TEXT COLLATE "C" NOT NULL,
    size BIGINT NOT NULL,
    document TEXT COLLATE "C" NOT NULL,
    UNIQUE(owner,provider,external_id)
);

CREATE TABLE library_snapshots (
    id TEXT COLLATE "C" PRIMARY KEY,
    owner TEXT COLLATE "C" NOT NULL,
    provider TEXT COLLATE "C" NOT NULL,
    revision TEXT COLLATE "C" NOT NULL,
    expires_at TEXT COLLATE "C" NOT NULL
);

CREATE TABLE library_snapshot_items (
    snapshot_id TEXT COLLATE "C" NOT NULL REFERENCES library_snapshots(id) ON DELETE CASCADE,
    position BIGINT NOT NULL,
    document TEXT COLLATE "C" NOT NULL,
    PRIMARY KEY(snapshot_id,position)
);

CREATE TABLE library_cursors (
    id TEXT COLLATE "C" PRIMARY KEY,
    snapshot_id TEXT COLLATE "C" NOT NULL REFERENCES library_snapshots(id) ON DELETE CASCADE,
    position BIGINT NOT NULL
);

CREATE TABLE playback_sessions (
    id TEXT COLLATE "C" PRIMARY KEY,
    auth_session TEXT COLLATE "C" NOT NULL,
    user_id TEXT COLLATE "C" NOT NULL,
    description TEXT COLLATE "C" NOT NULL,
    state TEXT COLLATE "C" NOT NULL,
    expires_at TEXT COLLATE "C" NOT NULL
);

CREATE TABLE config_operations (
    id TEXT COLLATE "C" PRIMARY KEY,
    config_path TEXT COLLATE "C" NOT NULL,
    idempotency_key TEXT COLLATE "C" NOT NULL,
    digest TEXT COLLATE "C" NOT NULL,
    previous_revision TEXT COLLATE "C" NOT NULL,
    next_revision TEXT COLLATE "C" NOT NULL,
    plugin_id TEXT COLLATE "C" NOT NULL,
    instance_id TEXT COLLATE "C" NOT NULL,
    enabled BIGINT NOT NULL CHECK(enabled IN (0, 1)),
    status TEXT COLLATE "C" NOT NULL CHECK(status IN ('prepared', 'saved', 'applied', 'notSaved', 'superseded')),
    rowid BIGINT GENERATED BY DEFAULT AS IDENTITY UNIQUE,
    UNIQUE(config_path, idempotency_key)
);

CREATE TABLE source_assets (
    id TEXT COLLATE "C" PRIMARY KEY,
    owner TEXT COLLATE "C" NOT NULL,
    track_id TEXT COLLATE "C" NOT NULL,
    version TEXT COLLATE "C" NOT NULL,
    current BIGINT NOT NULL CHECK(current IN (0,1)),
    document TEXT COLLATE "C" NOT NULL,
    created_at TEXT COLLATE "C" NOT NULL,
    invalidated_at TEXT COLLATE "C",
    file_sha512 BYTEA CHECK(file_sha512 IS NULL OR length(file_sha512)=64)
);

CREATE TABLE asset_evidence (
    id TEXT COLLATE "C" PRIMARY KEY,
    owner TEXT COLLATE "C" NOT NULL,
    asset_id TEXT COLLATE "C" NOT NULL REFERENCES source_assets(id),
    kind TEXT COLLATE "C" NOT NULL,
    origin TEXT COLLATE "C" NOT NULL,
    generation BIGINT NOT NULL CHECK(generation>0),
    status TEXT COLLATE "C" NOT NULL,
    digest BYTEA CHECK(digest IS NULL OR length(digest)=64),
    document TEXT COLLATE "C" NOT NULL,
    created_at TEXT COLLATE "C" NOT NULL,
    invalidated_at TEXT COLLATE "C",
    rowid BIGINT GENERATED BY DEFAULT AS IDENTITY UNIQUE,
    UNIQUE(asset_id,kind,origin,generation)
);

CREATE TABLE hash_jobs (
    id TEXT COLLATE "C" PRIMARY KEY,
    owner TEXT COLLATE "C" NOT NULL,
    asset_id TEXT COLLATE "C" NOT NULL REFERENCES source_assets(id),
    generation BIGINT NOT NULL CHECK(generation>0),
    state TEXT COLLATE "C" NOT NULL,
    automatic BIGINT NOT NULL CHECK(automatic IN (0,1)),
    document TEXT COLLATE "C" NOT NULL,
    created_at TEXT COLLATE "C" NOT NULL,
    updated_at TEXT COLLATE "C" NOT NULL
);

CREATE TABLE hash_conflicts (
    id TEXT COLLATE "C" PRIMARY KEY,
    owner TEXT COLLATE "C" NOT NULL,
    asset_id TEXT COLLATE "C" NOT NULL REFERENCES source_assets(id),
    provider_evidence_id TEXT COLLATE "C" NOT NULL REFERENCES asset_evidence(id),
    verified_evidence_id TEXT COLLATE "C" NOT NULL REFERENCES asset_evidence(id),
    document TEXT COLLATE "C" NOT NULL,
    resolved_at TEXT COLLATE "C",
    UNIQUE(provider_evidence_id,verified_evidence_id)
);

CREATE TABLE provider_scan_leases (
    owner TEXT COLLATE "C" NOT NULL,
    provider TEXT COLLATE "C" NOT NULL,
    last_generation BIGINT NOT NULL CHECK(last_generation>=0),
    active_job_id TEXT COLLATE "C" REFERENCES jobs(id),
    PRIMARY KEY(owner,provider)
);

CREATE TABLE fingerprint_jobs (
    id TEXT COLLATE "C" PRIMARY KEY,
    owner TEXT COLLATE "C" NOT NULL,
    asset_id TEXT COLLATE "C" NOT NULL REFERENCES source_assets(id),
    generation BIGINT NOT NULL CHECK(generation>0),
    state TEXT COLLATE "C" NOT NULL,
    automatic BIGINT NOT NULL CHECK(automatic IN (0,1)),
    request_digest TEXT COLLATE "C" NOT NULL,
    request_start_ms BIGINT NOT NULL,
    request_duration_ms BIGINT NOT NULL,
    config_revision TEXT COLLATE "C" NOT NULL,
    result_id TEXT COLLATE "C",
    document TEXT COLLATE "C" NOT NULL,
    created_at TEXT COLLATE "C" NOT NULL,
    updated_at TEXT COLLATE "C" NOT NULL
);

CREATE TABLE media_publications (
    id TEXT COLLATE "C" PRIMARY KEY,
    owner TEXT COLLATE "C" NOT NULL,
    object_id TEXT COLLATE "C" NOT NULL UNIQUE,
    purpose TEXT COLLATE "C" NOT NULL,
    target_id TEXT COLLATE "C" NOT NULL,
    generation BIGINT NOT NULL CHECK(generation>0),
    status TEXT COLLATE "C" NOT NULL,
    document TEXT COLLATE "C" NOT NULL,
    created_at TEXT COLLATE "C" NOT NULL,
    updated_at TEXT COLLATE "C" NOT NULL
);

CREATE TABLE fingerprint_indexes (
    id TEXT COLLATE "C" PRIMARY KEY,
    owner TEXT COLLATE "C" NOT NULL,
    asset_id TEXT COLLATE "C" NOT NULL REFERENCES source_assets(id),
    job_id TEXT COLLATE "C" NOT NULL REFERENCES fingerprint_jobs(id),
    publication_id TEXT COLLATE "C" NOT NULL UNIQUE REFERENCES media_publications(id),
    object_id TEXT COLLATE "C" NOT NULL UNIQUE,
    request_digest TEXT COLLATE "C" NOT NULL,
    current BIGINT NOT NULL CHECK(current IN (0,1)),
    document TEXT COLLATE "C" NOT NULL,
    computed_at TEXT COLLATE "C" NOT NULL
);
CREATE TABLE matching_revisions (
    owner TEXT COLLATE "C" PRIMARY KEY,
    revision BIGINT NOT NULL CHECK(revision>=0)
);

CREATE TABLE recordings (
    id TEXT COLLATE "C" PRIMARY KEY,
    owner TEXT COLLATE "C" NOT NULL,
    created_at TEXT COLLATE "C" NOT NULL,
    updated_at TEXT COLLATE "C" NOT NULL
);

CREATE TABLE recording_source_links (
    owner TEXT COLLATE "C" NOT NULL,
    source_id TEXT COLLATE "C" NOT NULL REFERENCES tracks(id),
    recording_id TEXT COLLATE "C" REFERENCES recordings(id),
    decision TEXT COLLATE "C" NOT NULL,
    revision BIGINT NOT NULL,
    PRIMARY KEY(owner,source_id)
);

CREATE TABLE match_exclusions (
    owner TEXT COLLATE "C" NOT NULL,
    left_source TEXT COLLATE "C" NOT NULL REFERENCES tracks(id),
    right_source TEXT COLLATE "C" NOT NULL REFERENCES tracks(id),
    excluded BIGINT NOT NULL CHECK(excluded IN(0,1)),
    revision BIGINT NOT NULL,
    PRIMARY KEY(owner,left_source,right_source),
    CHECK(left_source<right_source)
);

CREATE TABLE link_changes (
    sequence BIGINT NOT NULL,
    owner TEXT COLLATE "C" NOT NULL,
    revision BIGINT NOT NULL,
    operation_id TEXT COLLATE "C" NOT NULL,
    document TEXT COLLATE "C" NOT NULL,
    PRIMARY KEY(owner,sequence)
);

CREATE TABLE matching_candidates (
    id TEXT COLLATE "C" PRIMARY KEY,
    owner TEXT COLLATE "C" NOT NULL,
    left_source TEXT COLLATE "C" NOT NULL,
    right_source TEXT COLLATE "C" NOT NULL,
    left_asset TEXT COLLATE "C" NOT NULL,
    right_asset TEXT COLLATE "C" NOT NULL,
    score BIGINT NOT NULL,
    status TEXT COLLATE "C" NOT NULL,
    binding_digest TEXT COLLATE "C" NOT NULL,
    document TEXT COLLATE "C" NOT NULL,
    created_at TEXT COLLATE "C" NOT NULL,
    CHECK(left_source<right_source)
);

CREATE TABLE media_content_objects (
    id TEXT COLLATE "C" PRIMARY KEY,
    owner TEXT COLLATE "C" NOT NULL,
    source_id TEXT COLLATE "C" NOT NULL REFERENCES tracks(id),
    asset_id TEXT COLLATE "C" NOT NULL REFERENCES source_assets(id),
    publication_id TEXT COLLATE "C" NOT NULL UNIQUE REFERENCES media_publications(id),
    state TEXT COLLATE "C" NOT NULL CHECK(state IN ('available','unavailable')),
    document TEXT COLLATE "C" NOT NULL,
    created_at TEXT COLLATE "C" NOT NULL
);

CREATE TABLE media_selection_revisions (
    owner TEXT COLLATE "C" NOT NULL,
    source_id TEXT COLLATE "C" NOT NULL REFERENCES tracks(id),
    revision BIGINT NOT NULL CHECK(revision>=0),
    PRIMARY KEY(owner,source_id)
);

CREATE TABLE media_content_bindings (
    id TEXT COLLATE "C" PRIMARY KEY,
    owner TEXT COLLATE "C" NOT NULL,
    source_id TEXT COLLATE "C" NOT NULL REFERENCES tracks(id),
    object_id TEXT COLLATE "C" NOT NULL REFERENCES media_content_objects(id),
    asset_id TEXT COLLATE "C" NOT NULL REFERENCES source_assets(id),
    field TEXT COLLATE "C" NOT NULL,
    language TEXT COLLATE "C" NOT NULL,
    current BIGINT NOT NULL CHECK(current IN (0,1)),
    document TEXT COLLATE "C" NOT NULL,
    created_at TEXT COLLATE "C" NOT NULL
);

CREATE TABLE media_content_slots (
    owner TEXT COLLATE "C" NOT NULL,
    source_id TEXT COLLATE "C" NOT NULL REFERENCES tracks(id),
    field TEXT COLLATE "C" NOT NULL,
    language TEXT COLLATE "C" NOT NULL,
    binding_id TEXT COLLATE "C" NOT NULL REFERENCES media_content_bindings(id),
    manual_locked BIGINT NOT NULL CHECK(manual_locked IN (0,1)),
    PRIMARY KEY(owner,source_id,field,language)
);

CREATE TABLE media_selection_changes (
    owner TEXT COLLATE "C" NOT NULL,
    source_id TEXT COLLATE "C" NOT NULL REFERENCES tracks(id),
    revision BIGINT NOT NULL,
    operation TEXT COLLATE "C" NOT NULL,
    field TEXT COLLATE "C" NOT NULL,
    language TEXT COLLATE "C" NOT NULL,
    previous_binding_id TEXT COLLATE "C",
    next_binding_id TEXT COLLATE "C",
    manual_locked BIGINT NOT NULL,
    created_at TEXT COLLATE "C" NOT NULL,
    PRIMARY KEY(owner,source_id,revision,field,language)
);

CREATE TABLE media_garbage (
    id TEXT COLLATE "C" PRIMARY KEY,
    publication_id TEXT COLLATE "C" NOT NULL UNIQUE REFERENCES media_publications(id),
    object_id TEXT COLLATE "C" NOT NULL UNIQUE,
    state TEXT COLLATE "C" NOT NULL CHECK(state IN ('claimed','deleted')),
    created_at TEXT COLLATE "C" NOT NULL,
    updated_at TEXT COLLATE "C" NOT NULL
);

CREATE TABLE media_backups (
    id TEXT COLLATE "C" PRIMARY KEY,
    database_path TEXT COLLATE "C" NOT NULL UNIQUE,
    state TEXT COLLATE "C" NOT NULL CHECK(state IN ('preparing','prepared','finished')),
    object_count BIGINT NOT NULL DEFAULT 0,
    missing_count BIGINT NOT NULL DEFAULT 0,
    created_at TEXT COLLATE "C" NOT NULL,
    updated_at TEXT COLLATE "C" NOT NULL
);

CREATE TABLE media_backup_objects (
    backup_id TEXT COLLATE "C" NOT NULL REFERENCES media_backups(id),
    object_id TEXT COLLATE "C" NOT NULL,
    owner TEXT COLLATE "C" NOT NULL,
    publication_id TEXT COLLATE "C" NOT NULL,
    state TEXT COLLATE "C" NOT NULL CHECK(state IN ('pending','copied','missing')),
    document TEXT COLLATE "C" NOT NULL,
    PRIMARY KEY(backup_id,object_id)
);

CREATE TABLE enrichment_jobs (
    id TEXT COLLATE "C" PRIMARY KEY,
    owner TEXT COLLATE "C" NOT NULL,
    state TEXT COLLATE "C" NOT NULL CHECK(state IN ('queued','running','completed','failed','cancelled')),
    request TEXT COLLATE "C" NOT NULL,
    created_at TEXT COLLATE "C" NOT NULL,
    updated_at TEXT COLLATE "C" NOT NULL
);

CREATE TABLE enrichment_targets (
    job_id TEXT COLLATE "C" NOT NULL REFERENCES enrichment_jobs(id),
    source_id TEXT COLLATE "C" NOT NULL REFERENCES tracks(id),
    owner TEXT COLLATE "C" NOT NULL,
    state TEXT COLLATE "C" NOT NULL CHECK(state IN ('queued','running','completed','failed','cancelled')),
    generation BIGINT NOT NULL CHECK(generation>0),
    target TEXT COLLATE "C" NOT NULL,
    issues TEXT COLLATE "C" NOT NULL,
    failure_code TEXT COLLATE "C",
    preview_bytes BIGINT NOT NULL DEFAULT 0 CHECK(preview_bytes>=0),
    candidate_count BIGINT NOT NULL DEFAULT 0 CHECK(candidate_count>=0),
    PRIMARY KEY(job_id,source_id)
);

CREATE TABLE enrichment_candidates (
    id TEXT COLLATE "C" PRIMARY KEY,
    owner TEXT COLLATE "C" NOT NULL,
    job_id TEXT COLLATE "C" NOT NULL,
    source_id TEXT COLLATE "C" NOT NULL,
    generation BIGINT NOT NULL,
    object_id TEXT COLLATE "C" REFERENCES media_content_objects(id),
    expires_at TEXT COLLATE "C" NOT NULL,
    document TEXT COLLATE "C" NOT NULL,
    FOREIGN KEY(job_id,source_id) REFERENCES enrichment_targets(job_id,source_id)
);

CREATE TABLE writeback_jobs (
    id TEXT COLLATE "C" PRIMARY KEY,
    owner TEXT COLLATE "C" NOT NULL,
    source_id TEXT COLLATE "C" NOT NULL REFERENCES tracks(id),
    state TEXT COLLATE "C" NOT NULL CHECK(state IN ('queued','running','recovery','failed','succeeded','cancelled')),
    old_size BIGINT NOT NULL CHECK(old_size>0),
    work TEXT COLLATE "C" NOT NULL,
    error TEXT COLLATE "C",
    result TEXT COLLATE "C",
    commit_result TEXT COLLATE "C",
    created_at TEXT COLLATE "C" NOT NULL,
    updated_at TEXT COLLATE "C" NOT NULL
);

CREATE TABLE writeback_operations (
    owner TEXT COLLATE "C" NOT NULL,
    key TEXT COLLATE "C" NOT NULL,
    request_digest TEXT COLLATE "C" NOT NULL,
    binding_digest TEXT COLLATE "C" NOT NULL,
    job_id TEXT COLLATE "C" NOT NULL REFERENCES writeback_jobs(id),
    expires_at TEXT COLLATE "C" NOT NULL,
    PRIMARY KEY(owner,key)
);

CREATE TABLE source_albums (
    id TEXT COLLATE "C" PRIMARY KEY,
    owner TEXT COLLATE "C" NOT NULL,
    provider_id TEXT COLLATE "C" NOT NULL,
    name TEXT COLLATE "C" NOT NULL,
    revision BIGINT NOT NULL CHECK(revision>=1),
    created_at TEXT COLLATE "C" NOT NULL,
    updated_at TEXT COLLATE "C" NOT NULL
);

CREATE TABLE source_album_members (
    album_id TEXT COLLATE "C" NOT NULL REFERENCES source_albums(id),
    source_id TEXT COLLATE "C" NOT NULL REFERENCES tracks(id),
    position BIGINT NOT NULL CHECK(position>=0),
    PRIMARY KEY(album_id,source_id),
    UNIQUE(album_id,position)
);

CREATE TABLE releases (
    id TEXT COLLATE "C" PRIMARY KEY,
    owner TEXT COLLATE "C" NOT NULL,
    name TEXT COLLATE "C" NOT NULL,
    revision BIGINT NOT NULL CHECK(revision>=1),
    created_at TEXT COLLATE "C" NOT NULL,
    updated_at TEXT COLLATE "C" NOT NULL
);

CREATE TABLE release_albums (
    release_id TEXT COLLATE "C" NOT NULL REFERENCES releases(id),
    album_id TEXT COLLATE "C" NOT NULL REFERENCES source_albums(id),
    position BIGINT NOT NULL CHECK(position>=0),
    PRIMARY KEY(release_id,album_id),
    UNIQUE(release_id,position)
);

CREATE TABLE album_cover_bindings (
    id TEXT COLLATE "C" PRIMARY KEY,
    owner TEXT COLLATE "C" NOT NULL,
    target_kind TEXT COLLATE "C" NOT NULL CHECK(target_kind IN ('sourceAlbum','release')),
    target_id TEXT COLLATE "C" NOT NULL,
    object_id TEXT COLLATE "C" NOT NULL REFERENCES media_content_objects(id),
    target_revision BIGINT NOT NULL,
    source_id TEXT COLLATE "C" NOT NULL REFERENCES tracks(id),
    asset_id TEXT COLLATE "C" NOT NULL REFERENCES source_assets(id),
    asset_version TEXT COLLATE "C" NOT NULL,
    created_at TEXT COLLATE "C" NOT NULL
);

CREATE TABLE album_cover_heads (
    owner TEXT COLLATE "C" NOT NULL,
    target_kind TEXT COLLATE "C" NOT NULL CHECK(target_kind IN ('sourceAlbum','release')),
    target_id TEXT COLLATE "C" NOT NULL,
    revision BIGINT NOT NULL CHECK(revision>=1),
    binding_id TEXT COLLATE "C" NOT NULL REFERENCES album_cover_bindings(id),
    manual_locked BIGINT NOT NULL CHECK(manual_locked IN (0,1)),
    PRIMARY KEY(owner,target_kind,target_id)
);

CREATE TABLE album_changes (
    sequence BIGINT GENERATED BY DEFAULT AS IDENTITY PRIMARY KEY,
    owner TEXT COLLATE "C" NOT NULL,
    target_kind TEXT COLLATE "C" NOT NULL,
    target_id TEXT COLLATE "C" NOT NULL,
    document TEXT COLLATE "C" NOT NULL
);

CREATE TABLE media_derived_objects (
    id TEXT COLLATE "C" PRIMARY KEY,
    owner TEXT COLLATE "C" NOT NULL,
    publication_id TEXT COLLATE "C" NOT NULL UNIQUE REFERENCES media_publications(id),
    relationship_key TEXT COLLATE "C" NOT NULL,
    transform TEXT COLLATE "C" NOT NULL,
    parent_object_id TEXT COLLATE "C",
    job_id TEXT COLLATE "C",
    source_id TEXT COLLATE "C",
    generation BIGINT NOT NULL,
    state TEXT COLLATE "C" NOT NULL CHECK (state IN ('available','unavailable')),
    document TEXT COLLATE "C" NOT NULL,
    created_at TEXT COLLATE "C" NOT NULL
);
CREATE TABLE remote_playlists (
    id TEXT COLLATE "C" PRIMARY KEY,
    owner TEXT COLLATE "C" NOT NULL,
    instance_id TEXT COLLATE "C" NOT NULL,
    account_id TEXT COLLATE "C" NOT NULL,
    external_id TEXT COLLATE "C" NOT NULL,
    binding_revision BIGINT NOT NULL,
    revision BIGINT NOT NULL,
    document TEXT COLLATE "C" NOT NULL,
    catalog_job_id TEXT COLLATE "C",
    UNIQUE(owner,instance_id,account_id,external_id)
);

CREATE TABLE remote_sources (
    id TEXT COLLATE "C" PRIMARY KEY,
    owner TEXT COLLATE "C" NOT NULL,
    instance_id TEXT COLLATE "C" NOT NULL,
    account_id TEXT COLLATE "C" NOT NULL,
    external_id TEXT COLLATE "C" NOT NULL,
    document TEXT COLLATE "C" NOT NULL,
    UNIQUE(owner,instance_id,account_id,external_id)
);

CREATE TABLE remote_playlist_snapshots (
    playlist_id TEXT COLLATE "C" NOT NULL REFERENCES remote_playlists(id),
    revision BIGINT NOT NULL,
    owner TEXT COLLATE "C" NOT NULL,
    document TEXT COLLATE "C" NOT NULL,
    PRIMARY KEY(playlist_id,revision)
);

CREATE TABLE remote_sync_jobs (
    id TEXT COLLATE "C" PRIMARY KEY,
    owner TEXT COLLATE "C" NOT NULL,
    playlist_id TEXT COLLATE "C" NOT NULL REFERENCES remote_playlists(id),
    state TEXT COLLATE "C" NOT NULL CHECK(state IN ('queued','running','succeeded','failed','cancelled')),
    generation BIGINT NOT NULL,
    binding_revision BIGINT NOT NULL,
    document TEXT COLLATE "C" NOT NULL,
    created_at TEXT COLLATE "C" NOT NULL
);

CREATE TABLE personal_playlists (
    id TEXT COLLATE "C" PRIMARY KEY,
    owner TEXT COLLATE "C" NOT NULL,
    rule_revision BIGINT NOT NULL,
    hide_revision BIGINT NOT NULL,
    snapshot_revision BIGINT NOT NULL,
    document TEXT COLLATE "C" NOT NULL
);

CREATE TABLE personal_playlist_snapshots (
    playlist_id TEXT COLLATE "C" NOT NULL REFERENCES personal_playlists(id),
    revision BIGINT NOT NULL,
    owner TEXT COLLATE "C" NOT NULL,
    document TEXT COLLATE "C" NOT NULL,
    PRIMARY KEY(playlist_id,revision)
);

CREATE TABLE playlist_hidden_rules (
    id TEXT COLLATE "C" PRIMARY KEY,
    owner TEXT COLLATE "C" NOT NULL,
    playlist_id TEXT COLLATE "C" NOT NULL REFERENCES personal_playlists(id),
    active BIGINT NOT NULL CHECK(active IN(0,1)),
    document TEXT COLLATE "C" NOT NULL
);

CREATE TABLE playlist_changes (
    sequence BIGINT GENERATED BY DEFAULT AS IDENTITY PRIMARY KEY,
    owner TEXT COLLATE "C" NOT NULL,
    playlist_id TEXT COLLATE "C" NOT NULL REFERENCES personal_playlists(id),
    document TEXT COLLATE "C" NOT NULL
);

CREATE TABLE timeline_evidence (
    id TEXT COLLATE "C" PRIMARY KEY,
    owner TEXT COLLATE "C" NOT NULL,
    recording_id TEXT COLLATE "C" NOT NULL,
    from_source TEXT COLLATE "C" NOT NULL,
    to_source TEXT COLLATE "C" NOT NULL,
    revision BIGINT NOT NULL CHECK(revision>0),
    revoked_at TEXT COLLATE "C",
    document TEXT COLLATE "C" NOT NULL,
    created_at TEXT COLLATE "C" NOT NULL
);

CREATE TABLE processed_cache (
    id TEXT COLLATE "C" PRIMARY KEY,
    cache_key TEXT COLLATE "C" NOT NULL UNIQUE,
    owner TEXT COLLATE "C" NOT NULL,
    asset_id TEXT COLLATE "C" NOT NULL,
    asset_version TEXT COLLATE "C" NOT NULL,
    size_bytes BIGINT NOT NULL CHECK(size_bytes>0),
    sha256 TEXT COLLATE "C" NOT NULL,
    created_at TEXT COLLATE "C" NOT NULL,
    last_used_at TEXT COLLATE "C" NOT NULL,
    document TEXT COLLATE "C" NOT NULL
);

CREATE TABLE catalog_queries (
    id TEXT COLLATE "C" PRIMARY KEY,
    owner TEXT COLLATE "C" NOT NULL,
    query TEXT COLLATE "C" NOT NULL,
    revision TEXT COLLATE "C" NOT NULL,
    total BIGINT NOT NULL CHECK(total>=0),
    expires_at TEXT COLLATE "C" NOT NULL,
    cancelled BIGINT NOT NULL DEFAULT 0 CHECK(cancelled IN (0,1)),
    idempotency_key TEXT COLLATE "C" NOT NULL
);

CREATE TABLE catalog_query_items (
    query_id TEXT COLLATE "C" NOT NULL REFERENCES catalog_queries(id) ON DELETE CASCADE,
    position BIGINT NOT NULL CHECK(position>=0),
    document TEXT COLLATE "C" NOT NULL,
    PRIMARY KEY(query_id,position)
);

CREATE TABLE catalog_query_cursors (
    id TEXT COLLATE "C" PRIMARY KEY,
    query_id TEXT COLLATE "C" NOT NULL REFERENCES catalog_queries(id) ON DELETE CASCADE,
    position BIGINT NOT NULL CHECK(position>=0),
    UNIQUE(query_id,position)
);

CREATE TABLE personal_profiles (
    owner TEXT COLLATE "C" PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    nickname TEXT COLLATE "C"
);

CREATE TABLE personal_playback_receipts (
    owner TEXT COLLATE "C" NOT NULL,
    playback_session_id TEXT COLLATE "C" NOT NULL,
    source_track_id TEXT COLLATE "C" NOT NULL,
    recorded_at TEXT COLLATE "C" NOT NULL,
    expires_at TEXT COLLATE "C" NOT NULL,
    history_target TEXT COLLATE "C",
    PRIMARY KEY(owner,playback_session_id)
);

CREATE TABLE personal_collection_cursors (
    id TEXT COLLATE "C" PRIMARY KEY,
    owner TEXT COLLATE "C" NOT NULL,
    kind TEXT COLLATE "C" NOT NULL,
    revision TEXT COLLATE "C" NOT NULL,
    position BIGINT NOT NULL,
    expires_at TEXT COLLATE "C" NOT NULL
);

CREATE TABLE plugin_operations (
    id TEXT COLLATE "C" PRIMARY KEY,
    owner TEXT COLLATE "C" NOT NULL,
    document TEXT COLLATE "C" NOT NULL
);

CREATE TABLE plugin_settings (
    owner TEXT COLLATE "C" NOT NULL,
    plugin_id TEXT COLLATE "C" NOT NULL,
    revision BIGINT NOT NULL,
    document TEXT COLLATE "C" NOT NULL,
    PRIMARY KEY(owner,plugin_id)
);

CREATE TABLE matching_runs (
    owner TEXT COLLATE "C" PRIMARY KEY,
    document TEXT COLLATE "C" NOT NULL
);

CREATE TABLE matching_action_receipts (
    owner TEXT COLLATE "C" NOT NULL,
    idempotency_key TEXT COLLATE "C" NOT NULL,
    document TEXT COLLATE "C" NOT NULL,
    PRIMARY KEY(owner,idempotency_key)
);

CREATE TABLE works (
    id TEXT COLLATE "C" PRIMARY KEY,
    owner TEXT COLLATE "C" NOT NULL,
    content_type TEXT COLLATE "C" NOT NULL,
    title TEXT COLLATE "C" NOT NULL,
    description TEXT COLLATE "C" NOT NULL,
    revision BIGINT NOT NULL CHECK(revision>=1),
    document TEXT COLLATE "C" NOT NULL,
    show_in_track_list BIGINT NOT NULL DEFAULT 0 CHECK(show_in_track_list IN (0,1))
);

CREATE TABLE work_external_ids (
    work_id TEXT COLLATE "C" NOT NULL REFERENCES works(id) ON DELETE CASCADE,
    namespace TEXT COLLATE "C" NOT NULL,
    value TEXT COLLATE "C" NOT NULL,
    PRIMARY KEY(work_id,namespace,value)
);

CREATE TABLE work_credits (
    work_id TEXT COLLATE "C" NOT NULL REFERENCES works(id) ON DELETE CASCADE,
    role TEXT COLLATE "C" NOT NULL,
    name TEXT COLLATE "C" NOT NULL,
    PRIMARY KEY(work_id,role,name)
);

CREATE TABLE work_tags (
    work_id TEXT COLLATE "C" NOT NULL REFERENCES works(id) ON DELETE CASCADE,
    tag TEXT COLLATE "C" NOT NULL,
    PRIMARY KEY(work_id,tag)
);

CREATE TABLE work_packages (
    id TEXT COLLATE "C" PRIMARY KEY,
    owner TEXT COLLATE "C" NOT NULL,
    work_id TEXT COLLATE "C" NOT NULL REFERENCES works(id) ON DELETE CASCADE,
    provider_id TEXT COLLATE "C" NOT NULL,
    root_id TEXT COLLATE "C" NOT NULL,
    relative_path TEXT COLLATE "C" NOT NULL,
    revision BIGINT NOT NULL CHECK(revision>=1),
    document TEXT COLLATE "C" NOT NULL,
    kind TEXT COLLATE "C" NOT NULL DEFAULT 'directory' CHECK(kind IN ('directory','cd_dump')),
    UNIQUE(owner,provider_id,root_id,relative_path)
);

CREATE TABLE recording_default_sources (
    owner TEXT COLLATE "C" NOT NULL,
    recording_id TEXT COLLATE "C" NOT NULL REFERENCES recordings(id) ON DELETE CASCADE,
    source_id TEXT COLLATE "C" NOT NULL,
    PRIMARY KEY(owner,recording_id),
    FOREIGN KEY(owner,source_id) REFERENCES recording_source_links(owner,source_id) ON DELETE CASCADE
);

CREATE TABLE recording_cover_preferences (
    owner TEXT COLLATE "C" NOT NULL,
    recording_id TEXT COLLATE "C" NOT NULL REFERENCES recordings(id) ON DELETE CASCADE,
    revision BIGINT NOT NULL CHECK(revision>0),
    object_id TEXT COLLATE "C",
    PRIMARY KEY(owner,recording_id)
);

CREATE TABLE metadata_automation (
    id TEXT COLLATE "C" PRIMARY KEY,
    owner TEXT COLLATE "C" NOT NULL,
    scan_job_id TEXT COLLATE "C" NOT NULL REFERENCES jobs(id),
    scan_generation BIGINT NOT NULL,
    plan_digest TEXT COLLATE "C" NOT NULL,
    root_id TEXT COLLATE "C" NOT NULL,
    source_id TEXT COLLATE "C" NOT NULL REFERENCES tracks(id),
    asset_id TEXT COLLATE "C" NOT NULL,
    asset_version TEXT COLLATE "C" NOT NULL,
    reason TEXT COLLATE "C" NOT NULL CHECK(reason IN ('automatic','importLyrics','importArtwork','refreshMetadata')),
    state TEXT COLLATE "C" NOT NULL CHECK(state IN ('queued','preparing','running','completed','skipped','failed')),
    policy TEXT COLLATE "C",
    job_id TEXT COLLATE "C" REFERENCES enrichment_jobs(id),
    failure_code TEXT COLLATE "C",
    created_at TEXT COLLATE "C" NOT NULL,
    UNIQUE(scan_job_id,scan_generation,source_id,reason)
);

CREATE TABLE metadata_automation_actions (
    trigger_id TEXT COLLATE "C" NOT NULL REFERENCES "metadata_automation"(id),
    field TEXT COLLATE "C" NOT NULL,
    language TEXT COLLATE "C" NOT NULL,
    expected_revision BIGINT NOT NULL,
    document TEXT COLLATE "C" NOT NULL,
    PRIMARY KEY(trigger_id,field,language)
);

CREATE TABLE refresh_task_cancellations (
    job_id TEXT COLLATE "C" PRIMARY KEY REFERENCES jobs(id),
    requested_at TEXT COLLATE "C" NOT NULL,
    completed_at TEXT COLLATE "C"
);

CREATE TABLE retired_fingerprint_evidence (
    kind TEXT COLLATE "C" NOT NULL CHECK(kind IN ('job','index')),
    id TEXT COLLATE "C" NOT NULL,
    owner TEXT COLLATE "C" NOT NULL,
    document TEXT COLLATE "C" NOT NULL,
    retired_at TEXT COLLATE "C" NOT NULL,
    reason TEXT COLLATE "C" NOT NULL,
    PRIMARY KEY(kind,id)
);
CREATE TABLE music_tracks (
    id TEXT COLLATE "C" PRIMARY KEY,
    owner TEXT COLLATE "C" NOT NULL,
    title TEXT COLLATE "C" NOT NULL CHECK(length(trim(title))>0),
    cover_path TEXT COLLATE "C",
    genre TEXT COLLATE "C",
    year BIGINT,
    rating BIGINT CHECK(rating IS NULL OR (rating BETWEEN 1 AND 5)),
    origin TEXT COLLATE "C" NOT NULL DEFAULT 'manual' CHECK(origin IN ('manual','source','recording')),
    metadata_source_id TEXT COLLATE "C",
    metadata_locked BIGINT NOT NULL DEFAULT 0 CHECK(metadata_locked IN (0,1)),
    revision BIGINT NOT NULL DEFAULT 1 CHECK(revision>=1),
    created_at TEXT COLLATE "C" NOT NULL DEFAULT(musicfs_timestamp()),
    updated_at TEXT COLLATE "C" NOT NULL DEFAULT(musicfs_timestamp()),
    localized_titles TEXT COLLATE "C" NOT NULL DEFAULT '[]' CHECK(jsonb_typeof(localized_titles::jsonb)='array'),
    scraper_placeholder BIGINT NOT NULL DEFAULT 0 CHECK(scraper_placeholder IN (0,1)),
    UNIQUE(owner,id)
);

CREATE TABLE music_artists (
    id TEXT COLLATE "C" PRIMARY KEY,
    owner TEXT COLLATE "C" NOT NULL,
    name TEXT COLLATE "C" NOT NULL CHECK(length(trim(name))>0),
    names_revision BIGINT NOT NULL DEFAULT 1,
    UNIQUE(owner,name)
);

CREATE TABLE music_track_artists (
    track_id TEXT COLLATE "C" NOT NULL REFERENCES music_tracks(id) ON DELETE CASCADE,
    artist_id TEXT COLLATE "C" NOT NULL REFERENCES music_artists(id) ON DELETE CASCADE,
    position BIGINT NOT NULL CHECK(position>=0),
    PRIMARY KEY(track_id,artist_id),
    UNIQUE(track_id,position)
);

CREATE TABLE music_albums (
    id TEXT COLLATE "C" PRIMARY KEY,
    owner TEXT COLLATE "C" NOT NULL,
    name TEXT COLLATE "C" NOT NULL CHECK(length(trim(name))>0),
    external_id TEXT COLLATE "C",
    is_external BIGINT NOT NULL DEFAULT 0 CHECK(is_external IN (0,1)),
    cover_path TEXT COLLATE "C",
    publisher TEXT COLLATE "C",
    release_date TEXT COLLATE "C",
    origin TEXT COLLATE "C" NOT NULL DEFAULT 'manual' CHECK(origin IN ('manual','source','cd','tag')),
    tag_provider TEXT COLLATE "C",
    tag_name TEXT COLLATE "C",
    metadata_locked BIGINT NOT NULL DEFAULT 0 CHECK(metadata_locked IN (0,1)),
    revision BIGINT NOT NULL DEFAULT 1 CHECK(revision>=1),
    original_name TEXT COLLATE "C" NOT NULL DEFAULT '',
    source_links TEXT COLLATE "C" NOT NULL DEFAULT '[]' CHECK(jsonb_typeof(source_links::jsonb)='array'),
    UNIQUE(owner,tag_provider,tag_name)
);

CREATE TABLE music_manual_album_tracks (
    album_id TEXT COLLATE "C" NOT NULL REFERENCES music_albums(id) ON DELETE CASCADE,
    track_id TEXT COLLATE "C" NOT NULL REFERENCES music_tracks(id) ON DELETE CASCADE,
    position BIGINT NOT NULL CHECK(position>=0),
    PRIMARY KEY(album_id,track_id)
);

CREATE TABLE music_source_providers (
    provider_instance_id TEXT COLLATE "C" PRIMARY KEY,
    plugin_id TEXT COLLATE "C" NOT NULL CHECK(length(plugin_id)>0)
);

CREATE TABLE music_sources (
    id TEXT COLLATE "C" PRIMARY KEY REFERENCES tracks(id) ON DELETE CASCADE,
    owner TEXT COLLATE "C" NOT NULL,
    track_id TEXT COLLATE "C" NOT NULL,
    plugin_id TEXT COLLATE "C",
    provider_instance_id TEXT COLLATE "C" NOT NULL,
    external_id TEXT COLLATE "C" NOT NULL,
    created_at TEXT COLLATE "C" NOT NULL DEFAULT(musicfs_timestamp()),
    updated_at TEXT COLLATE "C" NOT NULL DEFAULT(musicfs_timestamp()),
    FOREIGN KEY(owner,track_id) REFERENCES music_tracks(owner,id),
    UNIQUE(owner,provider_instance_id,external_id)
);

CREATE TABLE music_album_source_refs (
    album_id TEXT COLLATE "C" NOT NULL REFERENCES music_albums(id) ON DELETE CASCADE,
    source_id TEXT COLLATE "C" NOT NULL REFERENCES tracks(id) ON DELETE CASCADE,
    origin_id TEXT COLLATE "C" NOT NULL,
    position BIGINT NOT NULL CHECK(position>=0),
    PRIMARY KEY(album_id,origin_id,source_id)
);

CREATE TABLE music_playlist_entries (
    owner TEXT COLLATE "C" NOT NULL,
    playlist_id TEXT COLLATE "C" NOT NULL,
    binding_id TEXT COLLATE "C" NOT NULL,
    entry_id TEXT COLLATE "C" NOT NULL,
    track_id TEXT COLLATE "C" NOT NULL,
    forced_source_id TEXT COLLATE "C",
    position BIGINT NOT NULL CHECK(position>=0),
    source_contribution BIGINT NOT NULL DEFAULT 0 CHECK(source_contribution IN (0,1) AND (source_contribution=0 OR forced_source_id IS NOT NULL)),
    created_at TEXT COLLATE "C" NOT NULL DEFAULT(musicfs_timestamp()),
    updated_at TEXT COLLATE "C" NOT NULL DEFAULT(musicfs_timestamp()),
    play_count BIGINT NOT NULL DEFAULT 0 CHECK(play_count>=0),
    PRIMARY KEY(owner,playlist_id,binding_id,entry_id),
    FOREIGN KEY(owner,track_id) REFERENCES music_tracks(owner,id)
);

CREATE TABLE content_history_pending (
    owner TEXT COLLATE "C" NOT NULL,
    type_id TEXT COLLATE "C" NOT NULL,
    event_id TEXT COLLATE "C" NOT NULL,
    work_id TEXT COLLATE "C" NOT NULL,
    work_title TEXT COLLATE "C" NOT NULL,
    source_id TEXT COLLATE "C" NOT NULL,
    track_title TEXT COLLATE "C" NOT NULL,
    recorded_at TEXT COLLATE "C" NOT NULL,
    PRIMARY KEY(owner,type_id,event_id)
);

CREATE TABLE personal_collection_revisions (
    owner TEXT COLLATE "C" NOT NULL,
    kind TEXT COLLATE "C" NOT NULL,
    revision BIGINT NOT NULL DEFAULT 0,
    created_at TEXT COLLATE "C" NOT NULL DEFAULT(musicfs_timestamp()),
    updated_at TEXT COLLATE "C" NOT NULL DEFAULT(musicfs_timestamp()),
    PRIMARY KEY(owner,kind)
);

CREATE TABLE music_album_scraped_fields (
    album_id TEXT COLLATE "C" NOT NULL REFERENCES music_albums(id) ON DELETE CASCADE,
    field TEXT COLLATE "C" NOT NULL CHECK(field IN ('albumDetails','albumTracks','artwork')),
    document TEXT COLLATE "C" NOT NULL CHECK(document::jsonb IS NOT NULL),
    PRIMARY KEY(album_id,field)
);

CREATE TABLE music_album_scraped_track_refs (
    album_id TEXT COLLATE "C" NOT NULL REFERENCES music_albums(id) ON DELETE CASCADE,
    slot TEXT COLLATE "C" NOT NULL,
    track_id TEXT COLLATE "C" NOT NULL REFERENCES music_tracks(id) ON DELETE CASCADE,
    plugin_id TEXT COLLATE "C" NOT NULL,
    release_id TEXT COLLATE "C" NOT NULL,
    position BIGINT NOT NULL CHECK(position>=0),
    external_id TEXT COLLATE "C" NOT NULL DEFAULT '',
    PRIMARY KEY(album_id,slot),
    UNIQUE(album_id,track_id)
);

CREATE TABLE music_artist_localized_names (
    artist_id TEXT COLLATE "C" NOT NULL REFERENCES music_artists(id) ON DELETE CASCADE,
    language TEXT COLLATE "C" NOT NULL,
    name TEXT COLLATE "C" NOT NULL,
    PRIMARY KEY(artist_id,language,name)
);

CREATE TABLE music_album_merged_slots (
    album_id TEXT COLLATE "C" NOT NULL REFERENCES music_albums(id) ON DELETE CASCADE,
    plugin_id TEXT COLLATE "C" NOT NULL,
    release_id TEXT COLLATE "C" NOT NULL,
    slot_key TEXT COLLATE "C" NOT NULL,
    track_id TEXT COLLATE "C" NOT NULL REFERENCES music_tracks(id) ON DELETE CASCADE,
    preferred BIGINT NOT NULL CHECK(preferred IN(0,1)),
    PRIMARY KEY(album_id,plugin_id,release_id,slot_key)
);

CREATE TABLE recommendation_pages (
    id BIGINT GENERATED BY DEFAULT AS IDENTITY PRIMARY KEY,
    owner_id TEXT COLLATE "C" NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    scope TEXT COLLATE "C" NOT NULL,
    server_day TEXT COLLATE "C" NOT NULL,
    successful BIGINT NOT NULL CHECK (successful IN (0, 1)),
    sources_json TEXT COLLATE "C" NOT NULL
);

CREATE TABLE playlist_links (
    id BIGINT GENERATED BY DEFAULT AS IDENTITY PRIMARY KEY,
    owner TEXT COLLATE "C" NOT NULL,
    platform TEXT COLLATE "C" NOT NULL,
    instance_id TEXT COLLATE "C" NOT NULL,
    account_id TEXT COLLATE "C" NOT NULL,
    external_id TEXT COLLATE "C" NOT NULL,
    personal_playlist_id TEXT COLLATE "C" REFERENCES personal_playlists(id) ON DELETE CASCADE,
    playlist_id TEXT COLLATE "C" GENERATED ALWAYS AS (coalesce(personal_playlist_id,'favorites')) STORED,
    catalog_job_id TEXT COLLATE "C" REFERENCES remote_sync_jobs(id),
    UNIQUE(platform,external_id)
);

CREATE TABLE playlist_link_additions (
    id BIGINT GENERATED BY DEFAULT AS IDENTITY PRIMARY KEY,
    link_id BIGINT NOT NULL REFERENCES playlist_links(id) ON DELETE CASCADE,
    track_id TEXT COLLATE "C" NOT NULL,
    attempts BIGINT NOT NULL DEFAULT 0,
    retry_at BIGINT NOT NULL DEFAULT 0,
    last_error TEXT COLLATE "C" NOT NULL DEFAULT '',
    UNIQUE(link_id,track_id)
);

CREATE TABLE online_downloads (
    id TEXT COLLATE "C" PRIMARY KEY,
    lookup_key TEXT COLLATE "C" NOT NULL,
    owner TEXT COLLATE "C" NOT NULL,
    plugin_id TEXT COLLATE "C" NOT NULL,
    source_id TEXT COLLATE "C" NOT NULL REFERENCES tracks(id) ON DELETE CASCADE,
    document TEXT COLLATE "C" NOT NULL CHECK(document::jsonb IS NOT NULL)
);

CREATE TABLE music_netease_asset_ids (
    asset_id TEXT COLLATE "C" PRIMARY KEY REFERENCES source_assets(id) ON DELETE CASCADE,
    netease_id TEXT COLLATE "C" CHECK (netease_id IS NULL OR length(netease_id)>0)
);
ALTER TABLE remote_playlists ADD FOREIGN KEY (catalog_job_id) REFERENCES remote_sync_jobs(id);

CREATE INDEX jobs_target ON jobs(owner,target,state);
CREATE INDEX tracks_provider ON tracks(owner,provider);
CREATE INDEX source_assets_track ON source_assets(owner,track_id,current);
CREATE UNIQUE INDEX source_assets_current ON source_assets(owner,track_id) WHERE current=1;
CREATE INDEX asset_evidence_lookup ON asset_evidence(owner,asset_id,kind,origin,generation);
CREATE UNIQUE INDEX hash_jobs_active ON hash_jobs(owner,asset_id) WHERE state IN ('queued','running');
CREATE INDEX hash_jobs_queue ON hash_jobs(state,automatic,created_at);
CREATE INDEX source_assets_hash ON source_assets(owner,file_sha512) WHERE current=1 AND file_sha512 IS NOT NULL;
CREATE INDEX hash_conflicts_asset ON hash_conflicts(owner,asset_id);
CREATE UNIQUE INDEX fingerprint_jobs_active ON fingerprint_jobs(owner,asset_id,request_digest) WHERE state IN ('queued','running');
CREATE INDEX fingerprint_jobs_queue ON fingerprint_jobs(state,automatic,created_at);
CREATE INDEX media_publications_pending ON media_publications(status,id);
CREATE UNIQUE INDEX media_publications_active_target ON media_publications(owner,purpose,target_id,generation) WHERE status IN ('prepared','written','published','referenced');
CREATE UNIQUE INDEX fingerprint_current_request ON fingerprint_indexes(owner,asset_id,request_digest) WHERE current=1;
CREATE INDEX fingerprint_indexes_asset ON fingerprint_indexes(owner,asset_id,id);
CREATE INDEX recordings_owner ON recordings(owner,id);
CREATE INDEX recording_links_members ON recording_source_links(owner,recording_id,source_id);
CREATE INDEX link_changes_owner ON link_changes(owner,sequence);
CREATE INDEX matching_candidates_owner ON matching_candidates(owner,status,score DESC,id);
CREATE INDEX media_content_owner ON media_content_objects(owner,source_id,id);
CREATE INDEX media_binding_history ON media_content_bindings(owner,source_id,created_at,id);
CREATE INDEX media_garbage_pending ON media_garbage(state,id);
CREATE INDEX media_backup_pins ON media_backup_objects(object_id);
CREATE INDEX enrichment_job_owner ON enrichment_jobs(owner,created_at,id);
CREATE INDEX enrichment_target_queue ON enrichment_targets(state,job_id,source_id);
CREATE INDEX enrichment_candidate_job ON enrichment_candidates(owner,job_id,source_id,id);
CREATE INDEX enrichment_candidate_object ON enrichment_candidates(object_id,expires_at);
CREATE INDEX writeback_job_queue ON writeback_jobs(state,updated_at,id);
CREATE INDEX writeback_source_fence ON writeback_jobs(owner,source_id,state);
CREATE INDEX source_albums_owner ON source_albums(owner,provider_id,id);
CREATE INDEX releases_owner ON releases(owner,id);
CREATE INDEX album_cover_history ON album_cover_bindings(owner,target_kind,target_id,id);
CREATE INDEX album_changes_target ON album_changes(owner,target_kind,target_id,sequence);
CREATE UNIQUE INDEX media_derived_available ON media_derived_objects(owner,relationship_key) WHERE state='available';
CREATE INDEX media_derived_job ON media_derived_objects(owner,job_id,source_id,generation);
CREATE INDEX remote_playlists_owner ON remote_playlists(owner,id);
CREATE UNIQUE INDEX remote_sync_active ON remote_sync_jobs(playlist_id) WHERE state IN ('queued','running');
CREATE INDEX remote_sync_queue ON remote_sync_jobs(state,created_at,id);
CREATE INDEX personal_playlists_owner ON personal_playlists(owner,id);
CREATE INDEX playlist_hidden_owner ON playlist_hidden_rules(owner,playlist_id,id);
CREATE INDEX playlist_changes_owner ON playlist_changes(owner,playlist_id,sequence);
CREATE INDEX timeline_evidence_owner ON timeline_evidence(owner,from_source,to_source);
CREATE INDEX processed_cache_owner ON processed_cache(owner,last_used_at);
CREATE UNIQUE INDEX jobs_active_plan ON jobs(owner,target,plan_digest) WHERE state IN ('queued','running','retry_wait');
CREATE INDEX jobs_due ON jobs(state,next_attempt_at,created_at);
CREATE INDEX catalog_query_owner ON catalog_queries(owner,expires_at);
CREATE UNIQUE INDEX catalog_query_idempotency ON catalog_queries(owner,idempotency_key) WHERE idempotency_key<>'';
CREATE INDEX personal_collection_cursors_owner ON personal_collection_cursors(owner,kind);
CREATE INDEX works_owner ON works(owner,id);
CREATE INDEX works_type ON works(owner,content_type,id);
CREATE INDEX work_external_value ON work_external_ids(namespace,value,work_id);
CREATE INDEX work_credit_name ON work_credits(name,work_id);
CREATE INDEX work_tag_name ON work_tags(tag,work_id);
CREATE INDEX work_packages_work ON work_packages(owner,work_id,id);
CREATE INDEX work_packages_kind ON work_packages(owner,work_id,kind);
CREATE INDEX metadata_automation_queue ON metadata_automation(state,created_at,id);
CREATE INDEX metadata_automation_scan ON metadata_automation(owner,scan_job_id,id);
CREATE INDEX jobs_metadata_refresh ON jobs(owner,created_at DESC,id DESC)
 WHERE (musicfs_parse_json(plan) #> musicfs_json_path('$.refreshMetadata')) IN ('true'::jsonb,'1'::jsonb);
CREATE INDEX music_tracks_title ON music_tracks(owner,title,id);
CREATE INDEX music_artist_tracks ON music_track_artists(artist_id,track_id);
CREATE INDEX music_album_names ON music_albums(owner,name,id);
CREATE INDEX music_track_albums ON music_manual_album_tracks(track_id,album_id);
CREATE INDEX music_track_sources ON music_sources(owner,track_id,id);
CREATE INDEX music_source_instance ON music_sources(provider_instance_id);
CREATE INDEX music_asset_observation_times ON source_assets(owner,track_id,created_at);
CREATE INDEX music_source_album_refs ON music_album_source_refs(source_id,album_id);
CREATE INDEX music_package_album_refs ON music_album_source_refs(origin_id);
CREATE INDEX music_album_artwork_objects ON album_cover_bindings(object_id,source_id);
CREATE INDEX music_album_artwork_sources ON album_cover_bindings(source_id,asset_id);
CREATE INDEX music_playlist_track ON music_playlist_entries(owner,track_id,playlist_id);
CREATE INDEX music_playlist_positions ON music_playlist_entries(owner,playlist_id,binding_id,position,entry_id);
CREATE INDEX content_history_delivery ON content_history_pending(type_id,owner,recorded_at,event_id);
CREATE INDEX music_special_playlist_order ON music_playlist_entries(owner,playlist_id,updated_at DESC,entry_id) WHERE binding_id='';
CREATE INDEX music_artist_alias_name ON music_artist_localized_names(lower(name COLLATE "C"),artist_id);
CREATE INDEX music_album_merged_slots_track ON music_album_merged_slots(track_id);
CREATE INDEX recommendation_page_history ON recommendation_pages(owner_id, scope, id DESC);
CREATE INDEX playlist_links_local ON playlist_links(owner,playlist_id);
CREATE INDEX playlist_link_additions_ready ON playlist_link_additions(retry_at,id);
CREATE INDEX online_downloads_source ON online_downloads(owner,source_id);
CREATE INDEX music_sources_by_track ON music_sources(track_id,owner,id);
CREATE VIEW music_observed_tracks AS
 SELECT t.id,t.owner,t.provider,t.external_id,coalesce(l.recording_id,t.id) AS track_id,
  coalesce(nullif(trim(t.data->>'title'),''),
           nullif(trim(t.data->>'displayName'),''),nullif(trim(t.path),''),nullif(trim(t.external_id),''),t.id) AS title,
  nullif(trim(t.data->>'genre'),'') AS genre, (t.data->>'year')::bigint AS year,
  CASE WHEN jsonb_typeof(t.data->'artists')='array' THEN t.data->'artists' END AS artists,
  nullif(trim(t.data->>'album'),'') AS album
 FROM (SELECT id,owner,provider,external_id,path,musicfs_parse_json(document) AS data FROM tracks) t
 LEFT JOIN recording_source_links l ON l.owner=t.owner AND l.source_id=t.id;

CREATE VIEW music_import_sources AS SELECT id FROM tracks;

CREATE VIEW music_refresh_metadata AS SELECT id FROM music_tracks;

CREATE VIEW music_imported_credits AS
 SELECT m.id AS track_id,m.owner,trim(a.value #>> '{}') AS name,min(a.ord)-1 AS position
 FROM music_tracks m JOIN music_observed_tracks o ON o.id=m.metadata_source_id AND o.track_id=m.id
 CROSS JOIN LATERAL jsonb_array_elements(o.artists) WITH ORDINALITY AS a(value,ord)
 WHERE m.metadata_locked=0 AND jsonb_typeof(a.value)='string' AND length(trim(a.value #>> '{}'))>0
 GROUP BY m.id,trim(a.value #>> '{}');

CREATE VIEW music_import_cd_albums AS SELECT id FROM works WHERE content_type='cd_album';

CREATE VIEW music_import_cd_packages AS SELECT id FROM work_packages;

CREATE VIEW music_track_covers AS
 SELECT s.track_id,b.object_id,p.object_id AS preferred,
  coalesce((o.document::jsonb->>'width')::bigint,0) AS width,
  coalesce((o.document::jsonb->>'height')::bigint,0) AS height
 FROM music_sources s JOIN tracks t ON t.id=s.id AND t.owner=s.owner
 JOIN source_assets a ON a.owner=t.owner AND a.id=t.asset_id AND a.track_id=t.id AND a.version=t.version AND a.current=1
 JOIN media_content_slots h ON h.owner=t.owner AND h.source_id=t.id AND h.field='artwork' AND h.language=''
 JOIN media_content_bindings b ON b.id=h.binding_id AND b.owner=h.owner AND b.source_id=h.source_id AND b.asset_id=t.asset_id
  AND b.field=h.field AND b.language=h.language AND b.current=1 AND (b.document::jsonb #>> '{target,assetVersion}')=t.version
 JOIN media_content_objects o ON o.id=b.object_id AND o.owner=b.owner AND o.source_id=t.id AND o.state='available'
 LEFT JOIN recording_cover_preferences p ON p.owner=s.owner AND p.recording_id=s.track_id
 WHERE (musicfs_parse_json(t.document)->>'availability')='available';

CREATE VIEW music_refresh_cover AS SELECT id FROM music_tracks;

CREATE VIEW music_refresh_album_cover AS SELECT id FROM music_albums;

CREATE VIEW music_album_tracks AS
 SELECT album_id,track_id,coalesce(
  (SELECT r.position FROM music_album_scraped_track_refs r WHERE r.album_id=members.album_id AND r.track_id=members.track_id),
  (SELECT max(r.position)+1 FROM music_album_scraped_track_refs r WHERE r.album_id=members.album_id)+min(position),
  min(position)) AS position
 FROM (
  SELECT album_id,track_id,position FROM music_manual_album_tracks
  UNION ALL SELECT a.album_id,s.track_id,a.position FROM music_album_source_refs a
   JOIN music_sources s ON s.id=a.source_id JOIN music_albums b ON b.id=a.album_id AND b.owner=s.owner
 ) members GROUP BY album_id,track_id;
CREATE FUNCTION recording_default_sources_member_moved_fn() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
 IF OLD.recording_id IS DISTINCT FROM NEW.recording_id THEN
  DELETE FROM recording_default_sources WHERE owner=OLD.owner AND recording_id=OLD.recording_id AND source_id=OLD.source_id;
 END IF;
 RETURN NEW;
END;
$$;
CREATE TRIGGER t99_recording_default_sources_member_moved
 AFTER UPDATE OF recording_id ON recording_source_links FOR EACH ROW EXECUTE FUNCTION recording_default_sources_member_moved_fn();

CREATE FUNCTION music_credit_owner_fn() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
 IF (SELECT owner FROM music_tracks WHERE id=NEW.track_id)<>(SELECT owner FROM music_artists WHERE id=NEW.artist_id) THEN
  RAISE EXCEPTION 'Artist and track owners differ' USING ERRCODE='23514';
 END IF;
 RETURN NEW;
END;
$$;
CREATE TRIGGER t98_music_credit_owner
 BEFORE INSERT ON music_track_artists FOR EACH ROW EXECUTE FUNCTION music_credit_owner_fn();

CREATE FUNCTION music_album_member_owner_fn() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
 IF (SELECT owner FROM music_tracks WHERE id=NEW.track_id)<>(SELECT owner FROM music_albums WHERE id=NEW.album_id) THEN
  RAISE EXCEPTION 'Album and track owners differ' USING ERRCODE='23514';
 END IF;
 RETURN NEW;
END;
$$;
CREATE TRIGGER t97_music_album_member_owner
 BEFORE INSERT ON music_manual_album_tracks FOR EACH ROW EXECUTE FUNCTION music_album_member_owner_fn();

CREATE FUNCTION music_credit_update_owner_fn() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
 IF (SELECT owner FROM music_tracks WHERE id=NEW.track_id)<>(SELECT owner FROM music_artists WHERE id=NEW.artist_id) THEN
  RAISE EXCEPTION 'Artist and track owners differ' USING ERRCODE='23514';
 END IF;
 RETURN NEW;
END;
$$;
CREATE TRIGGER t96_music_credit_update_owner
 BEFORE UPDATE OF track_id,artist_id ON music_track_artists FOR EACH ROW EXECUTE FUNCTION music_credit_update_owner_fn();

CREATE FUNCTION music_album_update_owner_fn() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
 IF (SELECT owner FROM music_tracks WHERE id=NEW.track_id)<>(SELECT owner FROM music_albums WHERE id=NEW.album_id) THEN
  RAISE EXCEPTION 'Album and track owners differ' USING ERRCODE='23514';
 END IF;
 RETURN NEW;
END;
$$;
CREATE TRIGGER t95_music_album_update_owner
 BEFORE UPDATE OF track_id,album_id ON music_manual_album_tracks FOR EACH ROW EXECUTE FUNCTION music_album_update_owner_fn();

CREATE FUNCTION music_source_provider_insert_fn() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
 UPDATE music_sources SET plugin_id=NEW.plugin_id,updated_at=musicfs_timestamp()
  WHERE provider_instance_id=NEW.provider_instance_id AND plugin_id IS DISTINCT FROM NEW.plugin_id;
 RETURN NEW;
END;
$$;
CREATE TRIGGER t94_music_source_provider_insert
 AFTER INSERT ON music_source_providers FOR EACH ROW EXECUTE FUNCTION music_source_provider_insert_fn();

CREATE FUNCTION music_source_album_owner_fn() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
 IF (SELECT owner FROM tracks WHERE id=NEW.source_id)<>(SELECT owner FROM music_albums WHERE id=NEW.album_id) THEN
  RAISE EXCEPTION 'Album and source owners differ' USING ERRCODE='23514';
 END IF;
 RETURN NEW;
END;
$$;
CREATE TRIGGER t93_music_source_album_owner
 BEFORE INSERT ON music_album_source_refs FOR EACH ROW EXECUTE FUNCTION music_source_album_owner_fn();

CREATE FUNCTION music_source_album_update_owner_fn() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
 IF (SELECT owner FROM tracks WHERE id=NEW.source_id)<>(SELECT owner FROM music_albums WHERE id=NEW.album_id) THEN
  RAISE EXCEPTION 'Album and source owners differ' USING ERRCODE='23514';
 END IF;
 RETURN NEW;
END;
$$;
CREATE TRIGGER t92_music_source_album_update_owner
 BEFORE UPDATE OF source_id,album_id ON music_album_source_refs FOR EACH ROW EXECUTE FUNCTION music_source_album_update_owner_fn();

CREATE FUNCTION music_import_source_fn() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
 INSERT INTO music_tracks(id,owner,title,genre,year,origin,metadata_source_id,created_at,updated_at)
  SELECT o.track_id,o.owner,o.title,o.genre,o.year,CASE WHEN o.track_id=o.id THEN 'source' ELSE 'recording' END,o.id,
   coalesce(r.created_at,(SELECT min(a.created_at) FROM source_assets a WHERE a.owner=o.owner AND a.track_id=o.id),
            musicfs_timestamp()),
   coalesce(r.updated_at,(SELECT max(a.created_at) FROM source_assets a WHERE a.owner=o.owner AND a.track_id=o.id),
            musicfs_timestamp())
  FROM music_observed_tracks o LEFT JOIN recordings r ON r.id=o.track_id AND r.owner=o.owner WHERE o.id=NEW.id
  ON CONFLICT(id) DO NOTHING;
  INSERT INTO music_sources(id,owner,track_id,plugin_id,provider_instance_id,external_id,created_at,updated_at)
  SELECT o.id,o.owner,o.track_id,p.plugin_id,o.provider,o.external_id,
   coalesce((SELECT min(a.created_at) FROM source_assets a WHERE a.owner=o.owner AND a.track_id=o.id),musicfs_timestamp()),
   coalesce((SELECT max(a.created_at) FROM source_assets a WHERE a.owner=o.owner AND a.track_id=o.id),musicfs_timestamp())
  FROM music_observed_tracks o LEFT JOIN music_source_providers p ON p.provider_instance_id=o.provider WHERE o.id=NEW.id
  ON CONFLICT(id) DO UPDATE SET track_id=excluded.track_id,plugin_id=excluded.plugin_id,
   provider_instance_id=excluded.provider_instance_id,external_id=excluded.external_id,updated_at=musicfs_timestamp()
  WHERE music_sources.track_id<>excluded.track_id OR music_sources.plugin_id IS DISTINCT FROM excluded.plugin_id
   OR music_sources.provider_instance_id<>excluded.provider_instance_id OR music_sources.external_id<>excluded.external_id;

  INSERT INTO music_albums(id,owner,name,origin,tag_provider,tag_name)
  SELECT replace(gen_random_uuid()::text,'-',''),owner,album,'tag',provider,album FROM music_observed_tracks WHERE id=NEW.id AND album IS NOT NULL
  ON CONFLICT(owner,tag_provider,tag_name) DO NOTHING;
  DELETE FROM music_album_source_refs WHERE source_id=NEW.id AND origin_id='tag';
  INSERT INTO music_album_source_refs(album_id,source_id,origin_id,position)
  SELECT a.id,o.id,'tag',0 FROM music_observed_tracks o JOIN music_albums a
  ON a.owner=o.owner AND a.tag_provider=o.provider AND a.tag_name=o.album WHERE o.id=NEW.id;
  INSERT INTO music_refresh_metadata SELECT track_id FROM music_observed_tracks WHERE id=NEW.id;
 RETURN NEW;
END;
$$;
CREATE TRIGGER t91_music_import_source
 INSTEAD OF INSERT ON music_import_sources FOR EACH ROW EXECUTE FUNCTION music_import_source_fn();

CREATE FUNCTION music_refresh_track_fn() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
 UPDATE music_tracks SET metadata_source_id=(SELECT s.id FROM music_sources s WHERE s.owner=music_tracks.owner
   AND s.track_id=music_tracks.id ORDER BY s.id LIMIT 1)
  WHERE id=NEW.id AND origin<>'manual' AND NOT EXISTS(SELECT 1 FROM music_sources s WHERE s.id=metadata_source_id AND s.track_id=NEW.id);
  UPDATE music_tracks SET (title,genre,year)=(SELECT o.title,o.genre,o.year FROM music_observed_tracks o WHERE o.id=metadata_source_id),
   revision=revision+1
  WHERE id=NEW.id AND origin<>'manual' AND metadata_locked=0 AND EXISTS(SELECT 1 FROM music_observed_tracks o
   WHERE o.id=metadata_source_id AND (o.title IS DISTINCT FROM music_tracks.title OR o.genre IS DISTINCT FROM music_tracks.genre OR o.year IS DISTINCT FROM music_tracks.year));
  INSERT INTO music_artists(id,owner,name) SELECT replace(gen_random_uuid()::text,'-',''),owner,name FROM music_imported_credits
  WHERE track_id=NEW.id ON CONFLICT(owner,name) DO NOTHING;
  UPDATE music_tracks SET revision=revision+1 WHERE id=NEW.id AND origin<>'manual' AND metadata_locked=0 AND metadata_source_id IS NOT NULL
  AND (EXISTS(SELECT artist_id,position FROM music_track_artists WHERE track_id=NEW.id
     EXCEPT SELECT a.id,c.position FROM music_imported_credits c JOIN music_artists a ON a.owner=c.owner AND a.name=c.name WHERE c.track_id=NEW.id)
   OR EXISTS(SELECT a.id,c.position FROM music_imported_credits c JOIN music_artists a ON a.owner=c.owner AND a.name=c.name WHERE c.track_id=NEW.id
     EXCEPT SELECT artist_id,position FROM music_track_artists WHERE track_id=NEW.id));
  DELETE FROM music_track_artists WHERE track_id=NEW.id AND EXISTS(SELECT 1 FROM music_tracks WHERE id=NEW.id
   AND metadata_locked=0 AND origin<>'manual' AND metadata_source_id IS NOT NULL)
  AND NOT EXISTS(SELECT 1 FROM music_imported_credits c JOIN music_artists a ON a.owner=c.owner AND a.name=c.name
   WHERE c.track_id=NEW.id AND a.id=music_track_artists.artist_id AND c.position=music_track_artists.position);
  INSERT INTO music_track_artists(track_id,artist_id,position) SELECT c.track_id,a.id,c.position FROM music_imported_credits c
  JOIN music_artists a ON a.owner=c.owner AND a.name=c.name WHERE c.track_id=NEW.id ON CONFLICT(track_id,artist_id) DO NOTHING;
 RETURN NEW;
END;
$$;
CREATE TRIGGER t90_music_refresh_track
 INSTEAD OF INSERT ON music_refresh_metadata FOR EACH ROW EXECUTE FUNCTION music_refresh_track_fn();

CREATE FUNCTION music_provider_renamed_fn() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
 IF OLD.provider<>NEW.provider THEN
  INSERT INTO music_source_providers(provider_instance_id,plugin_id)
   SELECT NEW.provider,plugin_id FROM music_source_providers WHERE provider_instance_id=OLD.provider
   ON CONFLICT(provider_instance_id) DO NOTHING;
   UPDATE music_albums SET tag_provider=NEW.provider WHERE tag_provider=OLD.provider AND owner=NEW.owner AND origin='tag';
 END IF;
 RETURN NEW;
END;
$$;
CREATE TRIGGER t89_music_provider_renamed
 BEFORE UPDATE OF provider ON tracks FOR EACH ROW EXECUTE FUNCTION music_provider_renamed_fn();

CREATE FUNCTION music_provider_rename_finished_fn() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
 IF OLD.provider<>NEW.provider THEN
  DELETE FROM music_source_providers WHERE provider_instance_id=OLD.provider AND NOT EXISTS(SELECT 1 FROM tracks WHERE provider=OLD.provider);
 END IF;
 RETURN NEW;
END;
$$;
CREATE TRIGGER t88_music_provider_rename_finished
 AFTER UPDATE OF provider ON tracks FOR EACH ROW EXECUTE FUNCTION music_provider_rename_finished_fn();

CREATE FUNCTION music_new_observation_fn() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
 INSERT INTO music_import_sources VALUES(NEW.id);
 RETURN NEW;
END;
$$;
CREATE TRIGGER t87_music_new_observation
 AFTER INSERT ON tracks FOR EACH ROW EXECUTE FUNCTION music_new_observation_fn();

CREATE FUNCTION music_changed_observation_fn() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
 IF OLD.provider<>NEW.provider OR OLD.external_id<>NEW.external_id
 OR (musicfs_parse_json(OLD.document) IS NULL)<>(musicfs_parse_json(NEW.document) IS NULL)
 OR musicfs_observation_metadata(OLD.document) IS DISTINCT FROM musicfs_observation_metadata(NEW.document) THEN
  INSERT INTO music_import_sources VALUES(NEW.id);
 END IF;
 RETURN NEW;
END;
$$;
CREATE TRIGGER t86_music_changed_observation
 AFTER UPDATE OF document,provider,external_id ON tracks FOR EACH ROW EXECUTE FUNCTION music_changed_observation_fn();

CREATE FUNCTION music_observation_timestamp_fn() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
 IF OLD.version<>NEW.version OR OLD.asset_id<>NEW.asset_id OR OLD.mime<>NEW.mime OR OLD.size<>NEW.size
 OR OLD.root_id<>NEW.root_id OR OLD.path<>NEW.path OR OLD.document IS DISTINCT FROM NEW.document THEN
  UPDATE music_sources SET updated_at=musicfs_timestamp() WHERE id=NEW.id;
 END IF;
 RETURN NEW;
END;
$$;
CREATE TRIGGER t85_music_observation_timestamp
 AFTER UPDATE ON tracks FOR EACH ROW EXECUTE FUNCTION music_observation_timestamp_fn();

CREATE FUNCTION music_asset_timestamp_fn() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
 IF OLD.document IS DISTINCT FROM NEW.document OR OLD.current<>NEW.current OR OLD.invalidated_at IS DISTINCT FROM NEW.invalidated_at OR OLD.file_sha512 IS DISTINCT FROM NEW.file_sha512 THEN
  UPDATE music_sources SET updated_at=musicfs_timestamp() WHERE id=NEW.track_id AND owner=NEW.owner;
 END IF;
 RETURN NEW;
END;
$$;
CREATE TRIGGER t84_music_asset_timestamp
 AFTER UPDATE ON source_assets FOR EACH ROW EXECUTE FUNCTION music_asset_timestamp_fn();

CREATE FUNCTION music_new_recording_link_fn() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
 INSERT INTO music_import_sources VALUES(NEW.source_id);
 RETURN NEW;
END;
$$;
CREATE TRIGGER t83_music_new_recording_link
 AFTER INSERT ON recording_source_links FOR EACH ROW EXECUTE FUNCTION music_new_recording_link_fn();

CREATE FUNCTION music_changed_recording_link_fn() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
 IF NEW.recording_id IS DISTINCT FROM OLD.recording_id THEN
  INSERT INTO music_import_sources VALUES(NEW.source_id);
   INSERT INTO music_refresh_metadata VALUES(coalesce(OLD.recording_id,OLD.source_id));
 END IF;
 RETURN NEW;
END;
$$;
CREATE TRIGGER t82_music_changed_recording_link
 AFTER UPDATE OF recording_id ON recording_source_links FOR EACH ROW EXECUTE FUNCTION music_changed_recording_link_fn();

CREATE FUNCTION music_removed_recording_link_fn() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
 INSERT INTO music_import_sources VALUES(OLD.source_id);
  INSERT INTO music_refresh_metadata VALUES(OLD.recording_id);
 RETURN OLD;
END;
$$;
CREATE TRIGGER t81_music_removed_recording_link
 AFTER DELETE ON recording_source_links FOR EACH ROW EXECUTE FUNCTION music_removed_recording_link_fn();
CREATE FUNCTION music_merge_curated_track_fn() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
 IF OLD.track_id=OLD.id AND NEW.track_id<>OLD.track_id THEN
  INSERT INTO music_manual_album_tracks(album_id,track_id,position)
   SELECT album_id,NEW.track_id,position FROM music_manual_album_tracks WHERE track_id=OLD.track_id
   ON CONFLICT(album_id,track_id) DO NOTHING;
   DELETE FROM music_track_artists WHERE track_id=NEW.track_id
   AND EXISTS(SELECT 1 FROM music_tracks WHERE id=NEW.track_id AND origin='recording' AND metadata_locked=0)
   AND EXISTS(SELECT 1 FROM music_tracks WHERE id=OLD.track_id AND metadata_locked=1);
   INSERT INTO music_track_artists(track_id,artist_id,position)
   SELECT NEW.track_id,a.artist_id,a.position FROM music_track_artists a JOIN music_tracks m ON m.id=a.track_id AND m.metadata_locked=1
   WHERE a.track_id=OLD.track_id AND EXISTS(SELECT 1 FROM music_tracks WHERE id=NEW.track_id AND origin='recording' AND metadata_locked=0);
   UPDATE music_tracks SET (title,cover_path,genre,year,rating,metadata_locked)=(SELECT title,cover_path,genre,year,rating,metadata_locked
    FROM music_tracks WHERE id=OLD.track_id), revision=revision+1
   WHERE id=NEW.track_id AND origin='recording' AND metadata_locked=0 AND EXISTS(SELECT 1 FROM music_tracks WHERE id=OLD.track_id AND metadata_locked=1);
 END IF;
 RETURN NEW;
END;
$$;
CREATE TRIGGER t80_music_merge_curated_track
 AFTER UPDATE OF track_id ON music_sources FOR EACH ROW EXECUTE FUNCTION music_merge_curated_track_fn();

CREATE FUNCTION music_new_source_album_fn() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
 INSERT INTO music_albums(id,owner,name,origin) VALUES(NEW.id,NEW.owner,NEW.name,'source');
 RETURN NEW;
END;
$$;
CREATE TRIGGER t79_music_new_source_album
 AFTER INSERT ON source_albums FOR EACH ROW EXECUTE FUNCTION music_new_source_album_fn();

CREATE FUNCTION music_changed_source_album_fn() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
 UPDATE music_albums SET name=NEW.name,revision=revision+1 WHERE id=NEW.id AND metadata_locked=0 AND name<>NEW.name;
 RETURN NEW;
END;
$$;
CREATE TRIGGER t78_music_changed_source_album
 AFTER UPDATE OF name ON source_albums FOR EACH ROW EXECUTE FUNCTION music_changed_source_album_fn();

CREATE FUNCTION music_removed_source_album_fn() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
 DELETE FROM music_albums WHERE id=OLD.id AND origin='source';
 RETURN OLD;
END;
$$;
CREATE TRIGGER t77_music_removed_source_album
 AFTER DELETE ON source_albums FOR EACH ROW EXECUTE FUNCTION music_removed_source_album_fn();

CREATE FUNCTION music_new_source_member_fn() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
 INSERT INTO music_album_source_refs VALUES(NEW.album_id,NEW.source_id,'source',NEW.position);
 RETURN NEW;
END;
$$;
CREATE TRIGGER t76_music_new_source_member
 AFTER INSERT ON source_album_members FOR EACH ROW EXECUTE FUNCTION music_new_source_member_fn();

CREATE FUNCTION music_changed_source_member_fn() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
 DELETE FROM music_album_source_refs WHERE origin_id='source' AND album_id=OLD.album_id AND source_id=OLD.source_id;
  INSERT INTO music_album_source_refs VALUES(NEW.album_id,NEW.source_id,'source',NEW.position);
 RETURN NEW;
END;
$$;
CREATE TRIGGER t75_music_changed_source_member
 AFTER UPDATE ON source_album_members FOR EACH ROW EXECUTE FUNCTION music_changed_source_member_fn();

CREATE FUNCTION music_removed_source_member_fn() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
 DELETE FROM music_album_source_refs WHERE origin_id='source' AND album_id=OLD.album_id AND source_id=OLD.source_id;
 RETURN OLD;
END;
$$;
CREATE TRIGGER t74_music_removed_source_member
 AFTER DELETE ON source_album_members FOR EACH ROW EXECUTE FUNCTION music_removed_source_member_fn();

CREATE FUNCTION music_import_cd_fn() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
 INSERT INTO music_albums(id,owner,name,external_id,is_external,origin)
  SELECT w.id,w.owner,w.title,(SELECT x.value->>'value' FROM jsonb_array_elements(w.document::jsonb->'externalIds') WITH ORDINALITY x(value,ord)
   WHERE x.value->>'namespace'='catalog_number' ORDER BY x.ord LIMIT 1),1,'cd'
  FROM works w WHERE w.id=NEW.id AND w.content_type='cd_album'
  ON CONFLICT(id) DO UPDATE SET name=excluded.name,external_id=excluded.external_id,revision=music_albums.revision+1
  WHERE music_albums.metadata_locked=0 AND (music_albums.name<>excluded.name OR music_albums.external_id IS DISTINCT FROM excluded.external_id);
 RETURN NEW;
END;
$$;
CREATE TRIGGER t73_music_import_cd
 INSTEAD OF INSERT ON music_import_cd_albums FOR EACH ROW EXECUTE FUNCTION music_import_cd_fn();

CREATE FUNCTION music_new_cd_album_fn() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
 IF NEW.content_type='cd_album' THEN
  INSERT INTO music_import_cd_albums VALUES(NEW.id);
 END IF;
 RETURN NEW;
END;
$$;
CREATE TRIGGER t72_music_new_cd_album
 AFTER INSERT ON works FOR EACH ROW EXECUTE FUNCTION music_new_cd_album_fn();

CREATE FUNCTION music_changed_cd_album_fn() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
 IF NEW.content_type='cd_album' THEN
  INSERT INTO music_import_cd_albums VALUES(NEW.id);
 END IF;
 RETURN NEW;
END;
$$;
CREATE TRIGGER t71_music_changed_cd_album
 AFTER UPDATE OF document ON works FOR EACH ROW EXECUTE FUNCTION music_changed_cd_album_fn();

CREATE FUNCTION music_removed_cd_album_fn() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
 IF OLD.content_type='cd_album' THEN
  DELETE FROM music_albums WHERE id=OLD.id AND origin='cd';
 END IF;
 RETURN OLD;
END;
$$;
CREATE TRIGGER t70_music_removed_cd_album
 AFTER DELETE ON works FOR EACH ROW EXECUTE FUNCTION music_removed_cd_album_fn();

CREATE FUNCTION music_import_cd_package_fn() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
 DELETE FROM music_album_source_refs WHERE origin_id=NEW.id;
  INSERT INTO music_album_source_refs(album_id,source_id,origin_id,position)
  SELECT a.id,s.id,p.id,min(n.ord)-1 FROM work_packages p JOIN music_albums a
  ON a.id=p.work_id AND a.owner=p.owner AND a.origin='cd' CROSS JOIN LATERAL jsonb_array_elements(p.document::jsonb->'nodes') WITH ORDINALITY n(value,ord)
  JOIN music_sources s ON s.id=(n.value->>'sourceTrackId') AND s.owner=p.owner
  WHERE p.id=NEW.id AND (n.value->>'kind')='audio' GROUP BY a.id,s.id,p.id;
 RETURN NEW;
END;
$$;
CREATE TRIGGER t69_music_import_cd_package
 INSTEAD OF INSERT ON music_import_cd_packages FOR EACH ROW EXECUTE FUNCTION music_import_cd_package_fn();

CREATE FUNCTION music_new_cd_package_fn() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
 INSERT INTO music_import_cd_packages VALUES(NEW.id);
 RETURN NEW;
END;
$$;
CREATE TRIGGER t68_music_new_cd_package
 AFTER INSERT ON work_packages FOR EACH ROW EXECUTE FUNCTION music_new_cd_package_fn();

CREATE FUNCTION music_changed_cd_package_fn() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
 INSERT INTO music_import_cd_packages VALUES(NEW.id);
 RETURN NEW;
END;
$$;
CREATE TRIGGER t67_music_changed_cd_package
 AFTER UPDATE OF document ON work_packages FOR EACH ROW EXECUTE FUNCTION music_changed_cd_package_fn();

CREATE FUNCTION music_removed_cd_package_fn() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
 DELETE FROM music_album_source_refs WHERE origin_id=OLD.id;
 RETURN OLD;
END;
$$;
CREATE TRIGGER t66_music_removed_cd_package
 AFTER DELETE ON work_packages FOR EACH ROW EXECUTE FUNCTION music_removed_cd_package_fn();

CREATE FUNCTION music_set_cover_fn() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
 UPDATE music_tracks SET cover_path=u.path,revision=revision+1
  FROM (SELECT (SELECT '/api/v1/media/'||object_id FROM music_track_covers WHERE track_id=NEW.id
   ORDER BY (object_id IS NOT DISTINCT FROM preferred) DESC,width*height DESC,least(width,height) DESC,object_id LIMIT 1) AS path) u
  WHERE music_tracks.id=NEW.id AND music_tracks.metadata_locked=0 AND music_tracks.cover_path IS DISTINCT FROM u.path;
 RETURN NEW;
END;
$$;
CREATE TRIGGER t65_music_set_cover
 INSTEAD OF INSERT ON music_refresh_cover FOR EACH ROW EXECUTE FUNCTION music_set_cover_fn();

CREATE FUNCTION music_track_updated_at_fn() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
 IF NEW.revision<>OLD.revision AND NEW.updated_at=OLD.updated_at THEN
  UPDATE music_tracks SET updated_at=musicfs_timestamp() WHERE id=NEW.id;
 END IF;
 RETURN NEW;
END;
$$;
CREATE TRIGGER t64_music_track_updated_at
 AFTER UPDATE OF revision ON music_tracks FOR EACH ROW EXECUTE FUNCTION music_track_updated_at_fn();

CREATE FUNCTION music_linked_cover_fn() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
 IF NEW.track_id<>OLD.track_id THEN
  INSERT INTO music_refresh_cover VALUES(OLD.track_id),(NEW.track_id);
 END IF;
 RETURN NEW;
END;
$$;
CREATE TRIGGER t63_music_linked_cover
 AFTER UPDATE OF track_id ON music_sources FOR EACH ROW EXECUTE FUNCTION music_linked_cover_fn();
CREATE FUNCTION music_track_version_cover_fn() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
 IF NEW.asset_id<>OLD.asset_id OR NEW.version<>OLD.version
 OR (musicfs_parse_json(NEW.document)->>'availability') IS DISTINCT FROM (musicfs_parse_json(OLD.document)->>'availability') THEN
  INSERT INTO music_refresh_cover SELECT track_id FROM music_sources WHERE id=NEW.id;
 END IF;
 RETURN NEW;
END;
$$;
CREATE TRIGGER t62_music_track_version_cover
 AFTER UPDATE OF document,asset_id,version ON tracks FOR EACH ROW EXECUTE FUNCTION music_track_version_cover_fn();

CREATE FUNCTION music_new_artwork_fn() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
 IF NEW.field='artwork' THEN
  INSERT INTO music_refresh_cover SELECT track_id FROM music_sources WHERE id=NEW.source_id;
 END IF;
 RETURN NEW;
END;
$$;
CREATE TRIGGER t61_music_new_artwork
 AFTER INSERT ON media_content_slots FOR EACH ROW EXECUTE FUNCTION music_new_artwork_fn();

CREATE FUNCTION music_changed_artwork_fn() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
 IF NEW.field='artwork' THEN
  INSERT INTO music_refresh_cover SELECT track_id FROM music_sources WHERE id=NEW.source_id;
 END IF;
 RETURN NEW;
END;
$$;
CREATE TRIGGER t60_music_changed_artwork
 AFTER UPDATE ON media_content_slots FOR EACH ROW EXECUTE FUNCTION music_changed_artwork_fn();

CREATE FUNCTION music_removed_artwork_fn() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
 IF OLD.field='artwork' THEN
  INSERT INTO music_refresh_cover SELECT track_id FROM music_sources WHERE id=OLD.source_id;
 END IF;
 RETURN OLD;
END;
$$;
CREATE TRIGGER t59_music_removed_artwork
 AFTER DELETE ON media_content_slots FOR EACH ROW EXECUTE FUNCTION music_removed_artwork_fn();

CREATE FUNCTION music_selected_artwork_fn() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
 INSERT INTO music_refresh_cover VALUES(NEW.recording_id);
 RETURN NEW;
END;
$$;
CREATE TRIGGER t58_music_selected_artwork
 AFTER INSERT ON recording_cover_preferences FOR EACH ROW EXECUTE FUNCTION music_selected_artwork_fn();

CREATE FUNCTION music_reselected_artwork_fn() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
 INSERT INTO music_refresh_cover VALUES(NEW.recording_id);
 RETURN NEW;
END;
$$;
CREATE TRIGGER t57_music_reselected_artwork
 AFTER UPDATE ON recording_cover_preferences FOR EACH ROW EXECUTE FUNCTION music_reselected_artwork_fn();

CREATE FUNCTION music_deselected_artwork_fn() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
 INSERT INTO music_refresh_cover VALUES(OLD.recording_id);
 RETURN OLD;
END;
$$;
CREATE TRIGGER t56_music_deselected_artwork
 AFTER DELETE ON recording_cover_preferences FOR EACH ROW EXECUTE FUNCTION music_deselected_artwork_fn();

CREATE FUNCTION music_artwork_state_fn() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
 IF OLD.state<>NEW.state THEN
  INSERT INTO music_refresh_cover SELECT track_id FROM music_sources WHERE id=NEW.source_id;
 END IF;
 RETURN NEW;
END;
$$;
CREATE TRIGGER t55_music_artwork_state
 AFTER UPDATE OF state ON media_content_objects FOR EACH ROW EXECUTE FUNCTION music_artwork_state_fn();

CREATE FUNCTION music_set_album_cover_fn() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
 UPDATE music_albums SET cover_path=u.path,revision=revision+1 FROM (
  SELECT (SELECT '/api/v1/media/'||b.object_id FROM album_cover_heads h
  JOIN album_cover_bindings b ON b.id=h.binding_id AND b.owner=h.owner
  JOIN source_albums a ON a.id=h.target_id AND a.owner=h.owner AND a.revision=b.target_revision
  JOIN tracks t ON t.id=b.source_id AND t.owner=b.owner AND t.asset_id=b.asset_id AND t.version=b.asset_version
  JOIN media_content_objects o ON o.id=b.object_id AND o.state='available'
  WHERE h.target_kind='sourceAlbum' AND h.target_id=NEW.id) AS path) u
  WHERE music_albums.id=NEW.id AND music_albums.origin='source' AND music_albums.metadata_locked=0 AND music_albums.cover_path IS DISTINCT FROM u.path;
 RETURN NEW;
END;
$$;
CREATE TRIGGER t54_music_set_album_cover
 INSTEAD OF INSERT ON music_refresh_album_cover FOR EACH ROW EXECUTE FUNCTION music_set_album_cover_fn();

CREATE FUNCTION music_new_album_cover_fn() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
 IF NEW.target_kind='sourceAlbum' THEN
  INSERT INTO music_refresh_album_cover VALUES(NEW.target_id);
 END IF;
 RETURN NEW;
END;
$$;
CREATE TRIGGER t53_music_new_album_cover
 AFTER INSERT ON album_cover_heads FOR EACH ROW EXECUTE FUNCTION music_new_album_cover_fn();

CREATE FUNCTION music_updated_album_cover_fn() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
 IF NEW.target_kind='sourceAlbum' THEN
  INSERT INTO music_refresh_album_cover VALUES(NEW.target_id);
 END IF;
 RETURN NEW;
END;
$$;
CREATE TRIGGER t52_music_updated_album_cover
 AFTER UPDATE ON album_cover_heads FOR EACH ROW EXECUTE FUNCTION music_updated_album_cover_fn();

CREATE FUNCTION music_album_cover_revision_fn() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
 INSERT INTO music_refresh_album_cover VALUES(NEW.id);
 RETURN NEW;
END;
$$;
CREATE TRIGGER t51_music_album_cover_revision
 AFTER UPDATE OF revision ON source_albums FOR EACH ROW EXECUTE FUNCTION music_album_cover_revision_fn();

CREATE FUNCTION music_album_cover_removed_fn() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
 IF OLD.target_kind='sourceAlbum' THEN
  INSERT INTO music_refresh_album_cover VALUES(OLD.target_id);
 END IF;
 RETURN OLD;
END;
$$;
CREATE TRIGGER t50_music_album_cover_removed
 AFTER DELETE ON album_cover_heads FOR EACH ROW EXECUTE FUNCTION music_album_cover_removed_fn();

CREATE FUNCTION music_album_artwork_state_fn() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
 IF OLD.state<>NEW.state THEN
  INSERT INTO music_refresh_album_cover SELECT DISTINCT target_id FROM album_cover_bindings WHERE object_id=NEW.id AND target_kind='sourceAlbum';
 END IF;
 RETURN NEW;
END;
$$;
CREATE TRIGGER t49_music_album_artwork_state
 AFTER UPDATE OF state ON media_content_objects FOR EACH ROW EXECUTE FUNCTION music_album_artwork_state_fn();

CREATE FUNCTION music_album_artwork_version_fn() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
 IF NEW.asset_id<>OLD.asset_id OR NEW.version<>OLD.version THEN
  INSERT INTO music_refresh_album_cover SELECT DISTINCT target_id FROM album_cover_bindings WHERE source_id=NEW.id AND target_kind='sourceAlbum';
 END IF;
 RETURN NEW;
END;
$$;
CREATE TRIGGER t48_music_album_artwork_version
 AFTER UPDATE OF asset_id,version ON tracks FOR EACH ROW EXECUTE FUNCTION music_album_artwork_version_fn();

CREATE FUNCTION music_playlist_source_owner_fn() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
 IF NEW.forced_source_id IS NOT NULL AND NOT EXISTS(
 SELECT 1 FROM music_sources WHERE id=NEW.forced_source_id AND owner=NEW.owner) THEN
  RAISE EXCEPTION 'Playlist source does not belong to owner' USING ERRCODE='23514';
 END IF;
 RETURN NEW;
END;
$$;
CREATE TRIGGER t47_music_playlist_source_owner
 BEFORE INSERT ON music_playlist_entries FOR EACH ROW EXECUTE FUNCTION music_playlist_source_owner_fn();

CREATE FUNCTION music_playlist_updated_source_owner_fn() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
 IF NEW.forced_source_id IS NOT NULL AND NOT EXISTS(
 SELECT 1 FROM music_sources WHERE id=NEW.forced_source_id AND owner=NEW.owner) THEN
  RAISE EXCEPTION 'Playlist source does not belong to owner' USING ERRCODE='23514';
 END IF;
 RETURN NEW;
END;
$$;
CREATE TRIGGER t46_music_playlist_updated_source_owner
 BEFORE UPDATE OF owner,forced_source_id ON music_playlist_entries FOR EACH ROW EXECUTE FUNCTION music_playlist_updated_source_owner_fn();

CREATE FUNCTION music_playlist_group_tracks_fn() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
 IF OLD.id=OLD.track_id AND NEW.track_id<>OLD.track_id THEN
  UPDATE music_playlist_entries SET track_id=NEW.track_id,updated_at=musicfs_timestamp()
   WHERE owner=NEW.owner AND binding_id<>'' AND track_id=OLD.track_id;
   UPDATE playlist_hidden_rules SET document=jsonb_set(
    jsonb_set(document::jsonb,'{Rule,source,trackId}',to_jsonb(NEW.track_id)),
    '{Allowed}',coalesce((SELECT jsonb_agg(CASE WHEN a.value->>'trackId'=OLD.track_id
      THEN jsonb_set(a.value,'{trackId}',to_jsonb(NEW.track_id)) ELSE a.value END ORDER BY a.ord)
      FROM jsonb_array_elements(document::jsonb->'Allowed') WITH ORDINALITY a(value,ord)), '[]'::jsonb)
   )::text
   WHERE owner=NEW.owner AND document::jsonb #>> '{Rule,source,trackId}'=OLD.track_id;
 END IF;
 RETURN NEW;
END;
$$;
CREATE TRIGGER t45_music_playlist_group_tracks
 AFTER UPDATE OF track_id ON music_sources FOR EACH ROW EXECUTE FUNCTION music_playlist_group_tracks_fn();

CREATE FUNCTION music_playlist_regroup_contribution_fn() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
 IF NEW.track_id<>OLD.track_id THEN
  UPDATE music_playlist_entries SET track_id=NEW.track_id,updated_at=musicfs_timestamp()
   WHERE owner=NEW.owner AND binding_id<>'' AND source_contribution=1 AND forced_source_id=NEW.id AND track_id<>NEW.track_id;
 END IF;
 RETURN NEW;
END;
$$;
CREATE TRIGGER t44_music_playlist_regroup_contribution
 AFTER UPDATE OF track_id ON music_sources FOR EACH ROW EXECUTE FUNCTION music_playlist_regroup_contribution_fn();

CREATE FUNCTION music_new_user_playlists_fn() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
 INSERT INTO personal_collection_revisions(owner,kind) VALUES(NEW.id,'favorites'),(NEW.id,'recently-played') ON CONFLICT DO NOTHING;
 RETURN NEW;
END;
$$;
CREATE TRIGGER t43_music_new_user_playlists
 AFTER INSERT ON users FOR EACH ROW EXECUTE FUNCTION music_new_user_playlists_fn();

CREATE FUNCTION music_playlist_version_fn() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
 UPDATE personal_collection_revisions SET updated_at=musicfs_timestamp() WHERE owner=NEW.owner AND kind=NEW.kind;
 RETURN NEW;
END;
$$;
CREATE TRIGGER t42_music_playlist_version
 AFTER UPDATE OF revision ON personal_collection_revisions FOR EACH ROW EXECUTE FUNCTION music_playlist_version_fn();

CREATE FUNCTION music_special_playlist_regroup_fn() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
 IF OLD.track_id<>NEW.track_id THEN
  UPDATE music_playlist_entries SET track_id=NEW.track_id WHERE owner=NEW.owner AND playlist_id='recently-played' AND binding_id='' AND forced_source_id=NEW.id;
   UPDATE personal_collection_revisions SET revision=revision+1 WHERE owner=OLD.owner AND kind='recently-played'
   AND EXISTS(SELECT 1 FROM music_playlist_entries WHERE owner=OLD.owner AND playlist_id='recently-played' AND binding_id='' AND forced_source_id=NEW.id);
   UPDATE personal_collection_revisions SET revision=revision+1 WHERE owner=OLD.owner AND kind='favorites'
   AND EXISTS(SELECT 1 FROM music_playlist_entries WHERE owner=OLD.owner AND playlist_id='favorites' AND binding_id='' AND track_id=OLD.track_id);
   INSERT INTO music_playlist_entries(owner,playlist_id,binding_id,entry_id,track_id,forced_source_id,position,created_at,updated_at)
   SELECT owner,'favorites','',NEW.track_id,NEW.track_id,forced_source_id,position,created_at,updated_at FROM music_playlist_entries p
   WHERE p.owner=OLD.owner AND p.playlist_id='favorites' AND p.binding_id='' AND p.track_id=OLD.track_id
   AND NOT EXISTS(SELECT 1 FROM music_sources WHERE track_id=OLD.track_id)
   AND EXISTS(SELECT 1 FROM music_tracks WHERE id=OLD.track_id AND origin<>'manual')
   ON CONFLICT(owner,playlist_id,binding_id,entry_id) DO NOTHING;
   DELETE FROM music_playlist_entries WHERE owner=OLD.owner AND playlist_id='favorites' AND binding_id='' AND track_id=OLD.track_id
   AND NOT EXISTS(SELECT 1 FROM music_sources WHERE track_id=OLD.track_id)
   AND EXISTS(SELECT 1 FROM music_tracks WHERE id=OLD.track_id AND origin<>'manual');
 END IF;
 RETURN NEW;
END;
$$;
CREATE TRIGGER t41_music_special_playlist_regroup
 AFTER UPDATE OF track_id ON music_sources FOR EACH ROW EXECUTE FUNCTION music_special_playlist_regroup_fn();

CREATE FUNCTION music_album_initial_original_name_fn() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
 IF NEW.original_name='' THEN
  UPDATE music_albums SET original_name=NEW.name WHERE id=NEW.id;
 END IF;
 RETURN NEW;
END;
$$;
CREATE TRIGGER t40_music_album_initial_original_name
 AFTER INSERT ON music_albums FOR EACH ROW EXECUTE FUNCTION music_album_initial_original_name_fn();

CREATE FUNCTION music_scraped_album_track_owner_fn() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
 IF (SELECT owner FROM music_albums WHERE id=NEW.album_id)<>(SELECT owner FROM music_tracks WHERE id=NEW.track_id) THEN
  RAISE EXCEPTION 'Album and scraped track owners differ' USING ERRCODE='23514';
 END IF;
 RETURN NEW;
END;
$$;
CREATE TRIGGER t39_music_scraped_album_track_owner
 BEFORE INSERT ON music_album_scraped_track_refs FOR EACH ROW EXECUTE FUNCTION music_scraped_album_track_owner_fn();
-- 创建初始管理员时由用户触发器同步生成收藏和最近播放的修订。
INSERT INTO users(id,role) VALUES ('admin','admin');
INSERT INTO library_revision(singleton,revision) VALUES (1,0);
-- migration: 002_library_operations.sql
-- 保存用户提交的全库操作及每次进度更新。请求按用户、任务种类和幂等键去重。
CREATE TABLE library_operations (
 id TEXT COLLATE "C" PRIMARY KEY,
 owner TEXT COLLATE "C" NOT NULL,
 kind TEXT COLLATE "C" NOT NULL CHECK(kind IN ('albumAutoScrape','bulkMerge')),
 request_key TEXT COLLATE "C" NOT NULL,
 payload TEXT COLLATE "C" NOT NULL,
 state TEXT COLLATE "C" NOT NULL CHECK(state IN ('queued','running','succeeded','failed','cancelled')),
 progress TEXT COLLATE "C" NOT NULL DEFAULT '{}',
 result TEXT COLLATE "C" NOT NULL DEFAULT '{}',
 failure TEXT COLLATE "C",
 created_at TEXT COLLATE "C" NOT NULL,
 updated_at TEXT COLLATE "C" NOT NULL,
 UNIQUE(owner,kind,request_key)
);
CREATE INDEX library_operations_ready ON library_operations(state,created_at,id);
CREATE INDEX library_operations_owner ON library_operations(owner,created_at,id);
-- migration: 003_music_album_tag_aliases.sql
-- 显式合并后保留原实例和标签名，后续扫描仍将该来源归入同一张专辑。
CREATE UNIQUE INDEX music_album_owner_id ON music_albums(owner,id);
CREATE TABLE music_album_tag_aliases (
 owner TEXT COLLATE "C" NOT NULL, provider TEXT COLLATE "C" NOT NULL, tag_name TEXT COLLATE "C" NOT NULL, album_id TEXT COLLATE "C" NOT NULL,
 PRIMARY KEY(owner,provider,tag_name), FOREIGN KEY(owner,album_id) REFERENCES music_albums(owner,id) ON DELETE CASCADE
);
CREATE INDEX music_album_tag_aliases_album ON music_album_tag_aliases(album_id);

CREATE OR REPLACE FUNCTION music_import_source_fn() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
 INSERT INTO music_tracks(id,owner,title,genre,year,origin,metadata_source_id,created_at,updated_at)
  SELECT o.track_id,o.owner,o.title,o.genre,o.year,CASE WHEN o.track_id=o.id THEN 'source' ELSE 'recording' END,o.id,
   coalesce(r.created_at,(SELECT min(a.created_at) FROM source_assets a WHERE a.owner=o.owner AND a.track_id=o.id),
            musicfs_timestamp()),
   coalesce(r.updated_at,(SELECT max(a.created_at) FROM source_assets a WHERE a.owner=o.owner AND a.track_id=o.id),
            musicfs_timestamp())
  FROM music_observed_tracks o LEFT JOIN recordings r ON r.id=o.track_id AND r.owner=o.owner WHERE o.id=NEW.id
  ON CONFLICT(id) DO NOTHING;
  INSERT INTO music_sources(id,owner,track_id,plugin_id,provider_instance_id,external_id,created_at,updated_at)
  SELECT o.id,o.owner,o.track_id,p.plugin_id,o.provider,o.external_id,
   coalesce((SELECT min(a.created_at) FROM source_assets a WHERE a.owner=o.owner AND a.track_id=o.id),musicfs_timestamp()),
   coalesce((SELECT max(a.created_at) FROM source_assets a WHERE a.owner=o.owner AND a.track_id=o.id),musicfs_timestamp())
  FROM music_observed_tracks o LEFT JOIN music_source_providers p ON p.provider_instance_id=o.provider WHERE o.id=NEW.id
  ON CONFLICT(id) DO UPDATE SET track_id=excluded.track_id,plugin_id=excluded.plugin_id,
   provider_instance_id=excluded.provider_instance_id,external_id=excluded.external_id,updated_at=musicfs_timestamp()
  WHERE music_sources.track_id<>excluded.track_id OR music_sources.plugin_id IS DISTINCT FROM excluded.plugin_id
   OR music_sources.provider_instance_id<>excluded.provider_instance_id OR music_sources.external_id<>excluded.external_id;

 INSERT INTO music_albums(id,owner,name,origin,tag_provider,tag_name)
 SELECT replace(gen_random_uuid()::text,'-',''),o.owner,o.album,'tag',o.provider,o.album FROM music_observed_tracks o
 WHERE o.id=NEW.id AND o.album IS NOT NULL AND NOT EXISTS(
  SELECT 1 FROM music_album_tag_aliases k WHERE k.owner=o.owner AND k.provider=o.provider AND k.tag_name=o.album)
 ON CONFLICT(owner,tag_provider,tag_name) DO NOTHING;
 DELETE FROM music_album_source_refs WHERE source_id=NEW.id AND origin_id='tag';
 INSERT INTO music_album_source_refs(album_id,source_id,origin_id,position)
 SELECT coalesce(k.album_id,a.id),o.id,'tag',0 FROM music_observed_tracks o
 LEFT JOIN music_album_tag_aliases k ON k.owner=o.owner AND k.provider=o.provider AND k.tag_name=o.album
 LEFT JOIN music_albums a ON a.owner=o.owner AND a.tag_provider=o.provider AND a.tag_name=o.album
 WHERE o.id=NEW.id AND coalesce(k.album_id,a.id) IS NOT NULL;
 INSERT INTO music_refresh_metadata SELECT track_id FROM music_observed_tracks WHERE id=NEW.id;
 RETURN NEW;
END;
$$;

CREATE OR REPLACE FUNCTION music_provider_renamed_fn() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
 IF OLD.provider<>NEW.provider THEN
  INSERT INTO music_source_providers(provider_instance_id,plugin_id)
   SELECT NEW.provider,plugin_id FROM music_source_providers WHERE provider_instance_id=OLD.provider
   ON CONFLICT(provider_instance_id) DO NOTHING;
  DELETE FROM music_album_tag_aliases WHERE owner=NEW.owner AND provider=OLD.provider
  AND EXISTS(SELECT 1 FROM music_album_tag_aliases dest WHERE dest.owner=NEW.owner AND dest.provider=NEW.provider
   AND dest.tag_name=music_album_tag_aliases.tag_name AND dest.album_id=music_album_tag_aliases.album_id);
  UPDATE music_album_tag_aliases SET provider=NEW.provider WHERE owner=NEW.owner AND provider=OLD.provider;
  UPDATE music_albums SET tag_provider=NEW.provider WHERE tag_provider=OLD.provider AND owner=NEW.owner AND origin='tag';
 END IF;
 RETURN NEW;
END;
$$;
-- migration: 004_music_album_source_tag_overrides.sql
-- 同一来源实例的同名标签可能对应不同发行。仅在真实音源的原标签仍匹配时采用逐源归属。
CREATE UNIQUE INDEX IF NOT EXISTS music_album_source_owner_id ON tracks(owner,id);
CREATE TABLE IF NOT EXISTS music_album_source_tag_overrides (
 owner TEXT COLLATE "C" NOT NULL, source_id TEXT COLLATE "C" NOT NULL, tag_name TEXT COLLATE "C" NOT NULL CHECK(length(trim(tag_name))>0),
 album_id TEXT COLLATE "C" NOT NULL, PRIMARY KEY(owner,source_id,tag_name),
 FOREIGN KEY(owner,source_id) REFERENCES tracks(owner,id) ON DELETE CASCADE,
 FOREIGN KEY(owner,album_id) REFERENCES music_albums(owner,id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS music_album_source_tag_overrides_album ON music_album_source_tag_overrides(owner,album_id);

CREATE OR REPLACE FUNCTION music_import_source_fn() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
 INSERT INTO music_tracks(id,owner,title,genre,year,origin,metadata_source_id,created_at,updated_at)
  SELECT o.track_id,o.owner,o.title,o.genre,o.year,CASE WHEN o.track_id=o.id THEN 'source' ELSE 'recording' END,o.id,
   coalesce(r.created_at,(SELECT min(a.created_at) FROM source_assets a WHERE a.owner=o.owner AND a.track_id=o.id),
            musicfs_timestamp()),
   coalesce(r.updated_at,(SELECT max(a.created_at) FROM source_assets a WHERE a.owner=o.owner AND a.track_id=o.id),
            musicfs_timestamp())
  FROM music_observed_tracks o LEFT JOIN recordings r ON r.id=o.track_id AND r.owner=o.owner WHERE o.id=NEW.id
  ON CONFLICT(id) DO NOTHING;
  INSERT INTO music_sources(id,owner,track_id,plugin_id,provider_instance_id,external_id,created_at,updated_at)
  SELECT o.id,o.owner,o.track_id,p.plugin_id,o.provider,o.external_id,
   coalesce((SELECT min(a.created_at) FROM source_assets a WHERE a.owner=o.owner AND a.track_id=o.id),musicfs_timestamp()),
   coalesce((SELECT max(a.created_at) FROM source_assets a WHERE a.owner=o.owner AND a.track_id=o.id),musicfs_timestamp())
  FROM music_observed_tracks o LEFT JOIN music_source_providers p ON p.provider_instance_id=o.provider WHERE o.id=NEW.id
  ON CONFLICT(id) DO UPDATE SET track_id=excluded.track_id,plugin_id=excluded.plugin_id,
   provider_instance_id=excluded.provider_instance_id,external_id=excluded.external_id,updated_at=musicfs_timestamp()
  WHERE music_sources.track_id<>excluded.track_id OR music_sources.plugin_id IS DISTINCT FROM excluded.plugin_id
   OR music_sources.provider_instance_id<>excluded.provider_instance_id OR music_sources.external_id<>excluded.external_id;

 INSERT INTO music_albums(id,owner,name,origin,tag_provider,tag_name)
 SELECT replace(gen_random_uuid()::text,'-',''),o.owner,o.album,'tag',o.provider,o.album FROM music_observed_tracks o
 WHERE o.id=NEW.id AND o.album IS NOT NULL AND NOT EXISTS(
  SELECT 1 FROM music_album_source_tag_overrides s WHERE s.owner=o.owner AND s.source_id=o.id AND s.tag_name=o.album)
 AND NOT EXISTS(
  SELECT 1 FROM music_album_tag_aliases k WHERE k.owner=o.owner AND k.provider=o.provider AND k.tag_name=o.album)
 ON CONFLICT(owner,tag_provider,tag_name) DO NOTHING;
 DELETE FROM music_album_source_refs WHERE source_id=NEW.id AND origin_id='tag';
 INSERT INTO music_album_source_refs(album_id,source_id,origin_id,position)
 SELECT coalesce(s.album_id,k.album_id,a.id),o.id,'tag',0 FROM music_observed_tracks o
 LEFT JOIN music_album_source_tag_overrides s ON s.owner=o.owner AND s.source_id=o.id AND s.tag_name=o.album
 LEFT JOIN music_album_tag_aliases k ON k.owner=o.owner AND k.provider=o.provider AND k.tag_name=o.album
 LEFT JOIN music_albums a ON a.owner=o.owner AND a.tag_provider=o.provider AND a.tag_name=o.album
 WHERE o.id=NEW.id AND coalesce(s.album_id,k.album_id,a.id) IS NOT NULL;
 INSERT INTO music_refresh_metadata SELECT track_id FROM music_observed_tracks WHERE id=NEW.id;
 RETURN NEW;
END;
$$;
-- migration: 005_music_album_release_identities.sql
-- 原生发行号由宿主从原始观测核实。实例间仅按同一账号、同一目录、同一发行号归一。
CREATE TABLE music_album_release_identities (
 owner TEXT COLLATE "C" NOT NULL, namespace TEXT COLLATE "C" NOT NULL, release_id TEXT COLLATE "C" NOT NULL, album_id TEXT COLLATE "C" NOT NULL,
 PRIMARY KEY(owner,namespace,release_id), UNIQUE(owner,album_id),
 FOREIGN KEY(owner,album_id) REFERENCES music_albums(owner,id) ON DELETE CASCADE DEFERRABLE INITIALLY DEFERRED,
 CHECK((namespace='netease' AND release_id ~ '^[1-9][0-9]{0,19}$')
    OR (namespace='qqmusic' AND release_id ~ '^[A-Za-z0-9]{1,64}$'))
);

-- 记住上一次真实的标签成员；同标签无编号重扫可以延续，标签改变后重新解析。
CREATE TABLE music_album_source_tag_history (
 owner TEXT COLLATE "C" NOT NULL, source_id TEXT COLLATE "C" NOT NULL, tag_name TEXT COLLATE "C" NOT NULL, album_id TEXT COLLATE "C" NOT NULL,
 PRIMARY KEY(owner,source_id), FOREIGN KEY(owner,source_id) REFERENCES tracks(owner,id) ON DELETE CASCADE,
 FOREIGN KEY(owner,album_id) REFERENCES music_albums(owner,id) ON DELETE CASCADE
);
CREATE INDEX music_album_source_history_album ON music_album_source_tag_history(owner,album_id);
INSERT INTO music_album_source_tag_history(owner,source_id,tag_name,album_id)
 SELECT o.owner,o.id,o.album,min(r.album_id) FROM music_observed_tracks o JOIN music_album_source_refs r ON r.source_id=o.id
 WHERE r.origin_id='tag' AND o.album IS NOT NULL AND NOT EXISTS(SELECT 1 FROM music_album_source_tag_overrides s
  WHERE s.owner=o.owner AND s.source_id=o.id AND s.tag_name=o.album) GROUP BY o.owner,o.id,o.album HAVING count(*)=1;
ALTER TABLE music_albums ADD COLUMN unresolved_tag TEXT COLLATE "C";
ALTER TABLE music_albums ADD COLUMN native_displaced BIGINT NOT NULL DEFAULT 0 CHECK(native_displaced IN (0,1));
-- 0 表示既有卡，1 表示扫描临时创建，2 表示临时卡已被编辑或选用。
ALTER TABLE music_albums ADD COLUMN native_generated BIGINT NOT NULL DEFAULT 0 CHECK(native_generated IN (0,1,2));
CREATE UNIQUE INDEX music_album_unresolved_tag ON music_albums(owner,tag_provider,unresolved_tag);

CREATE VIEW music_observed_album_releases AS
 SELECT id,owner,namespace,release_id FROM (
  SELECT id,owner,data #>> '{albumRelease,namespace}' AS namespace,data #>> '{albumRelease,id}' AS release_id
  FROM (SELECT id,owner,musicfs_parse_json(document) AS data FROM tracks) t
  WHERE jsonb_typeof(data #> '{albumRelease,namespace}')='string' AND jsonb_typeof(data #> '{albumRelease,id}')='string'
 ) raw WHERE (namespace='netease' AND release_id ~ '^[1-9][0-9]{0,19}$')
    OR (namespace='qqmusic' AND release_id ~ '^[A-Za-z0-9]{1,64}$');

-- 当前音源的逐源覆盖、实例原标签以及独立的原生声明。已有归属从不依赖歌曲标题比较。
CREATE VIEW music_source_album_choices AS
 SELECT o.id,o.owner,o.provider,o.album,n.namespace,n.release_id,s.album_id AS override_id,
  coalesce(k.album_id,a.id) AS legacy_id,h.album_id AS previous_id
 FROM music_observed_tracks o
 LEFT JOIN music_observed_album_releases n ON n.id=o.id
 LEFT JOIN music_album_source_tag_overrides s ON s.owner=o.owner AND s.source_id=o.id AND s.tag_name=o.album
 LEFT JOIN music_album_tag_aliases k ON k.owner=o.owner AND k.provider=o.provider AND k.tag_name=o.album
 LEFT JOIN music_albums a ON a.owner=o.owner AND a.tag_provider=o.provider AND a.tag_name=o.album
 LEFT JOIN music_album_source_tag_history h ON h.owner=o.owner AND h.source_id=o.id AND h.tag_name=o.album
 WHERE o.album IS NOT NULL;

CREATE VIEW music_album_selected_releases AS
 SELECT f.album_id,f.field,CASE (f.document::jsonb #>> '{pluginId}')
   WHEN 'musicfs.scraper.netease' THEN 'netease' WHEN 'musicfs.scraper.qqmusic' THEN 'qqmusic' END AS namespace,
  (f.document::jsonb #>> '{item,id}') AS release_id
 FROM music_album_scraped_fields f WHERE f.field IN ('albumDetails','albumTracks');

-- 链接只识别官方专辑路径。路径之外的数字、短链和歌曲链接均不能声明发行。
CREATE VIEW music_album_native_links AS
 SELECT a.id AS album_id,j.value->>'pluginId' AS plugin_id,
  j.value->>'url' AS url
 FROM music_albums a,jsonb_array_elements(a.source_links::jsonb) j;

CREATE VIEW music_album_native_edition_links AS
 SELECT album_id,CASE plugin_id WHEN 'musicfs.scraper.netease' THEN 'netease' ELSE 'qqmusic' END AS namespace,
 CASE
  WHEN plugin_id='musicfs.scraper.netease' AND substr(url,1,31)='https://music.163.com/album?id=' THEN substr(url,32)
  WHEN plugin_id='musicfs.scraper.netease' AND substr(url,1,33)='https://music.163.com/#/album?id=' THEN substr(url,34)
  WHEN plugin_id='musicfs.scraper.netease' AND substr(url,1,33)='https://music.163.com/m/album?id=' THEN substr(url,34)
  WHEN plugin_id='musicfs.scraper.qqmusic' AND substr(url,1,36)='https://y.qq.com/n/ryqq/albumDetail/' THEN substr(url,37)
  WHEN plugin_id='musicfs.scraper.qqmusic' AND substr(url,1,39)='https://y.qq.com/n/ryqq_v2/albumDetail/' THEN substr(url,40)
 END AS release_id
 FROM music_album_native_links WHERE plugin_id IN ('musicfs.scraper.netease','musicfs.scraper.qqmusic');

-- 每张卡只索引原生目录与发行号。完整曲表和链接 JSON 只在该字段更新时解析一次。
CREATE TABLE music_album_release_hints (
 owner TEXT COLLATE "C" NOT NULL,album_id TEXT COLLATE "C" NOT NULL,kind TEXT COLLATE "C" NOT NULL,
 namespace TEXT COLLATE "C" NOT NULL,release_id TEXT COLLATE "C" NOT NULL,
 PRIMARY KEY(owner,album_id,namespace,release_id,kind),
 FOREIGN KEY(owner,album_id) REFERENCES music_albums(owner,id) ON DELETE CASCADE
);
CREATE INDEX music_album_release_hint_album ON music_album_release_hints(album_id,kind);
CREATE INDEX music_album_release_hint_lookup ON music_album_release_hints(owner,namespace,release_id,album_id);
CREATE VIEW music_album_hint_entries AS
 SELECT album_id,'link' AS kind,namespace,coalesce(release_id,'') AS release_id FROM music_album_native_edition_links
 UNION ALL SELECT album_id,field,namespace,coalesce(release_id,'') FROM music_album_selected_releases WHERE namespace IS NOT NULL;
INSERT INTO music_album_release_hints(owner,album_id,kind,namespace,release_id)
 SELECT a.owner,h.album_id,h.kind,h.namespace,h.release_id FROM music_album_hint_entries h JOIN music_albums a ON a.id=h.album_id
 WHERE 1=1 ON CONFLICT DO NOTHING;
CREATE FUNCTION music_refresh_album_hints(target_id text,target_kind text) RETURNS void LANGUAGE plpgsql AS $$
BEGIN
 DELETE FROM music_album_release_hints h WHERE h.album_id=target_id AND h.kind=target_kind;
 INSERT INTO music_album_release_hints(owner,album_id,kind,namespace,release_id)
 SELECT a.owner,h.album_id,h.kind,h.namespace,h.release_id FROM music_album_hint_entries h JOIN music_albums a ON a.id=h.album_id
 WHERE h.album_id=target_id AND h.kind=target_kind ON CONFLICT DO NOTHING;
END;
$$;
CREATE FUNCTION music_album_link_hints_fn() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 PERFORM music_refresh_album_hints(NEW.id,'link'); RETURN NEW;
END;
$$;
CREATE TRIGGER music_album_link_hints_insert AFTER INSERT ON music_albums FOR EACH ROW WHEN(NEW.source_links<>'[]') EXECUTE FUNCTION music_album_link_hints_fn();
CREATE TRIGGER music_album_link_hints_update AFTER UPDATE OF source_links ON music_albums FOR EACH ROW WHEN(NEW.source_links<>OLD.source_links) EXECUTE FUNCTION music_album_link_hints_fn();
CREATE FUNCTION music_album_field_hints_fn() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF TG_OP<>'INSERT' AND (TG_OP='DELETE' OR OLD.album_id<>NEW.album_id OR OLD.field<>NEW.field) THEN
  PERFORM music_refresh_album_hints(OLD.album_id,OLD.field);
 END IF;
 IF TG_OP<>'DELETE' AND NEW.field IN ('albumDetails','albumTracks') THEN
  PERFORM music_refresh_album_hints(NEW.album_id,NEW.field);
 END IF;
 RETURN NULL;
END;
$$;
CREATE TRIGGER music_album_field_hints AFTER INSERT OR UPDATE OR DELETE ON music_album_scraped_fields FOR EACH ROW EXECUTE FUNCTION music_album_field_hints_fn();

-- 新实例先到时，只反查已经显式归并、仍有真实成员的唯一旧卡。按目录号反查，不按专辑名查找。
CREATE VIEW music_unforced_album_releases AS
 SELECT n.id,n.namespace,n.release_id FROM music_observed_album_releases n JOIN music_observed_tracks o ON o.id=n.id
 WHERE o.album IS NOT NULL AND NOT EXISTS(SELECT 1 FROM music_album_source_tag_overrides s
  WHERE s.owner=o.owner AND s.source_id=o.id AND s.tag_name=o.album);

-- 所有真实旧成员都有同版观测，或有同平台发行级佐证，且没有任何反证。
-- 逐源例外不能为其他音源认领发行。跨目录快照需要同平台的明确专辑链接佐证。
CREATE VIEW music_album_release_claims AS
 SELECT c.id AS source_id,a.id AS album_id,CASE WHEN c.legacy_id=a.id OR c.previous_id=a.id THEN 0 ELSE 1 END AS external_lookup
 FROM music_source_album_choices c JOIN music_albums a ON a.owner=c.owner AND a.origin<>'cd' AND a.id IN (
  SELECT c.legacy_id
  UNION ALL SELECT c.previous_id WHERE EXISTS(SELECT 1 FROM music_albums previous WHERE previous.id=c.previous_id AND
   (previous.metadata_locked=1 OR EXISTS(SELECT 1 FROM music_album_tag_aliases m WHERE m.owner=c.owner AND m.album_id=previous.id)))
  UNION ALL SELECT k.album_id FROM music_album_release_hints k WHERE k.owner=c.owner AND k.namespace=c.namespace
   AND k.release_id=c.release_id AND k.kind IN ('link','albumDetails')
   AND EXISTS(SELECT 1 FROM music_album_tag_aliases m WHERE m.owner=c.owner AND m.album_id=k.album_id)
   AND EXISTS(SELECT 1 FROM music_album_source_refs r WHERE r.album_id=k.album_id AND r.origin_id='tag'))
 WHERE c.namespace IS NOT NULL AND c.override_id IS NULL
 AND NOT EXISTS(SELECT 1 FROM music_album_release_hints k WHERE k.owner=c.owner AND k.namespace=c.namespace
  AND k.release_id=c.release_id AND k.album_id<>a.id AND NOT EXISTS(
   SELECT 1 FROM music_album_release_identities bound JOIN music_albums generated ON generated.id=bound.album_id
   WHERE c.previous_id=a.id AND bound.owner=c.owner AND bound.namespace=c.namespace AND bound.release_id=c.release_id
   AND bound.album_id=k.album_id AND generated.native_generated>0))
 AND NOT EXISTS(SELECT 1 FROM music_album_release_identities i WHERE i.owner=c.owner AND i.album_id=a.id)
 AND NOT EXISTS(SELECT 1 FROM music_album_release_hints f WHERE f.owner=c.owner AND f.album_id=a.id
  AND f.namespace=c.namespace AND f.release_id<>c.release_id)
 AND NOT EXISTS(SELECT 1 FROM music_album_source_refs r JOIN music_unforced_album_releases other ON other.id=r.source_id
  WHERE r.album_id=a.id AND r.origin_id='tag'
  AND (other.namespace<>c.namespace OR other.release_id<>c.release_id))
 AND ((EXISTS(SELECT 1 FROM music_album_release_hints f WHERE f.owner=c.owner AND f.album_id=a.id AND f.kind='albumDetails'
       AND f.namespace=c.namespace AND f.release_id=c.release_id)
   AND (c.previous_id=a.id OR EXISTS(SELECT 1 FROM music_album_tag_aliases k WHERE k.owner=c.owner AND k.album_id=a.id)
    OR EXISTS(SELECT 1 FROM music_album_source_refs r JOIN music_unforced_album_releases other ON other.id=r.source_id
     WHERE r.album_id=a.id AND r.origin_id='tag' AND other.namespace=c.namespace AND other.release_id=c.release_id)))
  OR (EXISTS(SELECT 1 FROM music_album_release_hints l WHERE l.owner=c.owner AND l.album_id=a.id AND l.kind='link' AND l.namespace=c.namespace AND l.release_id=c.release_id)
   AND (c.previous_id=a.id OR EXISTS(SELECT 1 FROM music_album_tag_aliases k WHERE k.owner=c.owner AND k.album_id=a.id))
   AND (c.previous_id=a.id OR NOT EXISTS(SELECT 1 FROM music_album_release_hints l WHERE l.owner=c.owner AND l.album_id=a.id AND l.namespace<>c.namespace)
    OR EXISTS(SELECT 1 FROM music_album_source_refs r JOIN music_unforced_album_releases other ON other.id=r.source_id
     WHERE r.album_id=a.id AND r.origin_id='tag'
     AND other.namespace=c.namespace AND other.release_id=c.release_id)))
  -- 跨目录的手工曲表可延续已有成员的身份：音源确实占有选用的曲位，每一条非人工例外的真实来源都有同版证据。
  OR (c.previous_id=a.id AND (a.metadata_locked=1 OR EXISTS(SELECT 1 FROM music_album_tag_aliases m WHERE m.owner=c.owner AND m.album_id=a.id))
   AND EXISTS(SELECT 1 FROM music_sources s JOIN music_album_scraped_track_refs slot ON slot.track_id=s.track_id AND slot.album_id=a.id
    WHERE s.id=c.id AND s.owner=c.owner)
   AND NOT EXISTS(SELECT 1 FROM music_album_source_refs r JOIN music_observed_tracks o ON o.id=r.source_id
    WHERE r.album_id=a.id AND r.origin_id='tag'
    AND NOT EXISTS(SELECT 1 FROM music_album_source_tag_overrides x WHERE x.owner=o.owner AND x.source_id=o.id AND x.tag_name=o.album)
    AND NOT EXISTS(SELECT 1 FROM music_observed_album_releases n WHERE n.id=o.id AND n.namespace=c.namespace AND n.release_id=c.release_id)))
  OR (c.previous_id=a.id AND NOT EXISTS(SELECT 1 FROM music_album_selected_releases f WHERE f.album_id=a.id)
   AND NOT EXISTS(SELECT 1 FROM music_album_source_refs r WHERE r.album_id=a.id AND r.origin_id='tag'
    AND NOT EXISTS(SELECT 1 FROM music_unforced_album_releases other WHERE other.id=r.source_id))));

-- 已定版专辑的同名新音源暂存为本实例的未识别专辑，防止纯标签把新歌直接归入已知发行。
CREATE VIEW music_unidentified_album_sources AS
 SELECT c.id,c.owner,c.provider,c.album FROM music_source_album_choices c
 WHERE c.override_id IS NULL AND c.namespace IS NULL AND c.previous_id IS NULL AND c.legacy_id IS NOT NULL
 AND (EXISTS(SELECT 1 FROM music_album_release_identities i WHERE i.owner=c.owner AND i.album_id=c.legacy_id)
  OR EXISTS(SELECT 1 FROM music_album_selected_releases f WHERE f.album_id=c.legacy_id)
  OR EXISTS(SELECT 1 FROM music_album_release_hints l WHERE l.owner=c.owner AND l.album_id=c.legacy_id AND l.kind='link' AND l.release_id<>''));

-- 已确认的历史成员回到原卡。另一张已人工干预的卡保持其身份和成员，仅保留原成员的例外。
CREATE VIEW music_proven_legacy_members AS
 SELECT c.id,c.owner,c.namespace,c.release_id,c.previous_id AS retained_id,i.album_id AS generated_id
 FROM music_source_album_choices c JOIN music_album_release_identities i ON i.owner=c.owner AND i.namespace=c.namespace AND i.release_id=c.release_id
 JOIN music_albums old ON old.id=c.previous_id AND old.owner=c.owner AND old.native_generated=0
 JOIN music_albums transient ON transient.id=i.album_id AND transient.native_generated>0
 WHERE c.override_id IS NULL AND c.previous_id<>i.album_id
 AND (old.metadata_locked=1 OR EXISTS(SELECT 1 FROM music_album_scraped_fields f WHERE f.album_id=old.id)
  OR EXISTS(SELECT 1 FROM music_album_tag_aliases k WHERE k.owner=c.owner AND k.album_id=old.id)
  OR EXISTS(SELECT 1 FROM music_album_source_tag_overrides x WHERE x.owner=c.owner AND x.album_id=old.id)
  OR EXISTS(SELECT 1 FROM music_manual_album_tracks m WHERE m.album_id=old.id))
 AND EXISTS(SELECT 1 FROM music_album_source_refs r WHERE r.source_id=c.id AND r.album_id=old.id AND r.origin_id='tag')
 AND EXISTS(SELECT 1 FROM music_album_release_claims h WHERE h.source_id=c.id AND h.album_id=old.id)
 AND NOT EXISTS(SELECT 1 FROM music_album_release_claims h WHERE h.source_id=c.id AND h.album_id<>old.id);

-- 只有扫描器自己创建、从未被选用、仍然只有同版自动来源的临时卡可以退役。
CREATE VIEW music_album_release_recoveries AS
 SELECT p.* FROM music_proven_legacy_members p JOIN music_albums a ON a.id=p.generated_id
 WHERE a.native_generated=1 AND a.origin='tag' AND a.tag_provider IS NULL AND a.tag_name IS NULL AND a.unresolved_tag IS NULL
 AND a.metadata_locked=0 AND a.name=a.original_name AND a.source_links='[]' AND a.is_external=0
 AND a.external_id IS NULL AND a.cover_path IS NULL AND a.publisher IS NULL AND a.release_date IS NULL
 AND NOT EXISTS(SELECT 1 FROM idempotency receipt WHERE receipt.owner=p.owner AND receipt.route IN
  ('music/albums/'||a.id,'music/albums/scraped-clear/'||a.id,'music/albums/merge-tracks/'||a.id,'music/albums/metadata-merge/'||a.id))
 AND NOT EXISTS(SELECT 1 FROM music_manual_album_tracks m WHERE m.album_id=a.id)
 AND NOT EXISTS(SELECT 1 FROM music_album_scraped_fields f WHERE f.album_id=a.id)
 AND NOT EXISTS(SELECT 1 FROM music_album_scraped_track_refs f WHERE f.album_id=a.id)
 AND NOT EXISTS(SELECT 1 FROM music_album_merged_slots m WHERE m.album_id=a.id)
 AND NOT EXISTS(SELECT 1 FROM music_album_tag_aliases k WHERE k.owner=p.owner AND k.album_id=a.id)
 AND NOT EXISTS(SELECT 1 FROM music_album_source_tag_overrides x WHERE x.owner=p.owner AND x.album_id=a.id)
 AND NOT EXISTS(SELECT 1 FROM music_album_source_tag_history h WHERE h.owner=p.owner AND h.album_id=a.id AND NOT EXISTS(
  SELECT 1 FROM music_album_source_refs r WHERE r.album_id=a.id AND r.source_id=h.source_id AND r.origin_id='tag'))
 AND NOT EXISTS(SELECT 1 FROM music_album_source_refs r WHERE r.album_id=a.id AND (r.origin_id<>'tag' OR NOT EXISTS(
  SELECT 1 FROM music_source_album_choices other WHERE other.id=r.source_id AND other.previous_id=a.id AND other.override_id IS NULL
  AND (other.namespace IS NULL OR (other.namespace=p.namespace AND other.release_id=p.release_id)))));

CREATE FUNCTION music_protect_generated_album_fn() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 UPDATE music_albums SET native_generated=2 WHERE id=NEW.album_id AND native_generated=1;
 RETURN NEW;
END;
$$;
CREATE TRIGGER music_protect_generated_0 AFTER INSERT OR UPDATE OF album_id ON music_manual_album_tracks
 FOR EACH ROW EXECUTE FUNCTION music_protect_generated_album_fn();
CREATE TRIGGER music_protect_generated_1 AFTER INSERT OR UPDATE OF album_id ON music_album_scraped_fields
 FOR EACH ROW EXECUTE FUNCTION music_protect_generated_album_fn();
CREATE TRIGGER music_protect_generated_2 AFTER INSERT OR UPDATE OF album_id ON music_album_source_tag_overrides
 FOR EACH ROW EXECUTE FUNCTION music_protect_generated_album_fn();
CREATE TRIGGER music_protect_generated_3 AFTER INSERT OR UPDATE OF album_id ON music_album_tag_aliases
 FOR EACH ROW EXECUTE FUNCTION music_protect_generated_album_fn();
CREATE FUNCTION music_recover_album_release_fn() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 UPDATE music_tracks SET revision=revision+1,updated_at=musicfs_timestamp()
 WHERE owner=NEW.owner AND id IN (SELECT s.track_id FROM music_album_source_refs r JOIN music_sources s ON s.id=r.source_id WHERE r.album_id=NEW.generated_id);
 UPDATE music_albums SET revision=revision+1 WHERE id=NEW.retained_id;
 INSERT INTO music_album_source_refs(album_id,source_id,origin_id,position)
 SELECT NEW.retained_id,r.source_id,r.origin_id,r.position FROM music_album_source_refs r WHERE r.album_id=NEW.generated_id
 ON CONFLICT(album_id,origin_id,source_id) DO NOTHING;
 UPDATE music_album_source_tag_history SET album_id=NEW.retained_id WHERE owner=NEW.owner AND album_id=NEW.generated_id;
 UPDATE music_album_release_identities SET album_id=NEW.retained_id WHERE owner=NEW.owner AND namespace=NEW.namespace
  AND release_id=NEW.release_id AND album_id=NEW.generated_id;
 DELETE FROM music_albums WHERE owner=NEW.owner AND id=NEW.generated_id;
 RETURN NEW;
END;
$$;
CREATE TRIGGER music_recover_album_release INSTEAD OF INSERT ON music_album_release_recoveries FOR EACH ROW EXECUTE FUNCTION music_recover_album_release_fn();

-- 最终标签归属同时用于成员写入与有效专辑集合的修订判断。
CREATE VIEW music_album_source_destinations AS
 SELECT coalesce(c.override_id,CASE WHEN c.previous_id<>i.album_id THEN
  (SELECT p.retained_id FROM music_proven_legacy_members p WHERE p.id=c.id) END,i.album_id,c.previous_id,
  (SELECT u.id FROM music_unidentified_album_sources p JOIN music_albums u
   ON u.owner=p.owner AND u.tag_provider=p.provider AND u.unresolved_tag=p.album WHERE p.id=c.id),c.legacy_id) AS album_id,c.id
 FROM music_source_album_choices c
 LEFT JOIN music_album_release_identities i ON i.owner=c.owner AND i.namespace=c.namespace AND i.release_id=c.release_id;

-- 只记录已有音源的逻辑曲目成员集合发生改变的专辑。手工归属、同录音另一来源仍在时不计移除。
CREATE VIEW music_album_membership_changes AS
 SELECT r.source_id,r.album_id,s.track_id FROM music_album_source_refs r JOIN music_sources s ON s.id=r.source_id
 WHERE r.origin_id='tag' AND NOT EXISTS(SELECT 1 FROM music_album_source_destinations d WHERE d.id=r.source_id AND d.album_id=r.album_id)
 AND NOT EXISTS(SELECT 1 FROM music_manual_album_tracks m WHERE m.album_id=r.album_id AND m.track_id=s.track_id)
 AND NOT EXISTS(SELECT 1 FROM music_album_source_refs other JOIN music_sources os ON os.id=other.source_id
  WHERE other.album_id=r.album_id AND os.track_id=s.track_id AND (other.source_id<>r.source_id OR other.origin_id<>'tag'))
 UNION ALL
 SELECT d.id,d.album_id,s.track_id FROM music_album_source_destinations d JOIN music_sources s ON s.id=d.id
 WHERE EXISTS(SELECT 1 FROM music_album_source_refs old_ref WHERE old_ref.source_id=d.id AND old_ref.origin_id='tag' AND old_ref.album_id<>d.album_id)
 AND NOT EXISTS(SELECT 1 FROM music_album_tracks m WHERE m.album_id=d.album_id AND m.track_id=s.track_id);

CREATE OR REPLACE FUNCTION music_import_source_fn() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
 INSERT INTO music_tracks(id,owner,title,genre,year,origin,metadata_source_id,created_at,updated_at)
  SELECT o.track_id,o.owner,o.title,o.genre,o.year,CASE WHEN o.track_id=o.id THEN 'source' ELSE 'recording' END,o.id,
   coalesce(r.created_at,(SELECT min(a.created_at) FROM source_assets a WHERE a.owner=o.owner AND a.track_id=o.id),
            musicfs_timestamp()),
   coalesce(r.updated_at,(SELECT max(a.created_at) FROM source_assets a WHERE a.owner=o.owner AND a.track_id=o.id),
            musicfs_timestamp())
  FROM music_observed_tracks o LEFT JOIN recordings r ON r.id=o.track_id AND r.owner=o.owner WHERE o.id=NEW.id
  ON CONFLICT(id) DO NOTHING;
  INSERT INTO music_sources(id,owner,track_id,plugin_id,provider_instance_id,external_id,created_at,updated_at)
  SELECT o.id,o.owner,o.track_id,p.plugin_id,o.provider,o.external_id,
   coalesce((SELECT min(a.created_at) FROM source_assets a WHERE a.owner=o.owner AND a.track_id=o.id),musicfs_timestamp()),
   coalesce((SELECT max(a.created_at) FROM source_assets a WHERE a.owner=o.owner AND a.track_id=o.id),musicfs_timestamp())
  FROM music_observed_tracks o LEFT JOIN music_source_providers p ON p.provider_instance_id=o.provider WHERE o.id=NEW.id
  ON CONFLICT(id) DO UPDATE SET track_id=excluded.track_id,plugin_id=excluded.plugin_id,
   provider_instance_id=excluded.provider_instance_id,external_id=excluded.external_id,updated_at=musicfs_timestamp()
  WHERE music_sources.track_id<>excluded.track_id OR music_sources.plugin_id IS DISTINCT FROM excluded.plugin_id
   OR music_sources.provider_instance_id<>excluded.provider_instance_id OR music_sources.external_id<>excluded.external_id;


 -- 按账号串行更新自动归属。锁定两张潜在候选后，在下一条语句的新快照中重读人工编辑/外键引用。
 PERFORM pg_advisory_xact_lock(1978594172,hashtext(t.owner)) FROM tracks t WHERE t.id=NEW.id;
 PERFORM 1 FROM music_albums a WHERE a.id IN (
  SELECT unnest(ARRAY[c.previous_id,i.album_id]) FROM music_source_album_choices c JOIN music_album_release_identities i
  ON i.owner=c.owner AND i.namespace=c.namespace AND i.release_id=c.release_id
  WHERE c.id=NEW.id AND c.override_id IS NULL AND c.previous_id<>i.album_id)
 ORDER BY a.id FOR UPDATE;
 INSERT INTO music_album_release_recoveries
 SELECT p.* FROM music_album_release_recoveries p WHERE p.id=NEW.id;
 INSERT INTO music_album_release_identities(owner,namespace,release_id,album_id)
 SELECT c.owner,c.namespace,c.release_id,coalesce((SELECT h.album_id FROM music_album_release_claims h
  WHERE h.source_id=c.id ORDER BY h.external_lookup DESC,h.album_id LIMIT 1),replace(gen_random_uuid()::text,'-',''))
 FROM music_source_album_choices c WHERE c.id=NEW.id AND c.override_id IS NULL AND c.namespace IS NOT NULL
 AND NOT EXISTS(SELECT 1 FROM music_album_release_identities i WHERE i.owner=c.owner AND i.namespace=c.namespace AND i.release_id=c.release_id)
 ON CONFLICT DO NOTHING;
 -- 外键在事务提交时检查；登记先决定唯一专辑，再只为首次见到的身份建卡。
 INSERT INTO music_albums(id,owner,name,origin,native_generated)
 SELECT i.album_id,c.owner,c.album,'tag',1 FROM music_source_album_choices c JOIN music_album_release_identities i
 ON i.owner=c.owner AND i.namespace=c.namespace AND i.release_id=c.release_id
 WHERE c.id=NEW.id AND c.override_id IS NULL AND NOT EXISTS(SELECT 1 FROM music_albums a WHERE a.id=i.album_id)
 ON CONFLICT(id) DO NOTHING;

 INSERT INTO music_albums(id,owner,name,origin,tag_provider,tag_name)
 SELECT replace(gen_random_uuid()::text,'-',''),c.owner,c.album,'tag',c.provider,c.album FROM music_source_album_choices c
 WHERE c.id=NEW.id AND c.override_id IS NULL AND c.namespace IS NULL AND c.previous_id IS NULL AND c.legacy_id IS NULL
 ON CONFLICT(owner,tag_provider,tag_name) DO NOTHING;
 INSERT INTO music_albums(id,owner,name,origin,tag_provider,unresolved_tag)
 SELECT replace(gen_random_uuid()::text,'-',''),u.owner,u.album,'tag',u.provider,u.album FROM music_unidentified_album_sources u
 WHERE u.id=NEW.id ON CONFLICT(owner,tag_provider,unresolved_tag) DO NOTHING;

 UPDATE music_albums SET native_displaced=1 WHERE origin='tag' AND native_displaced=0
 AND id IN (SELECT r.album_id FROM music_album_source_refs r WHERE r.source_id=NEW.id AND r.origin_id='tag')
 AND EXISTS(SELECT 1 FROM music_source_album_choices c JOIN music_album_source_destinations d ON d.id=c.id
  WHERE c.id=NEW.id AND c.namespace IS NOT NULL AND c.override_id IS NULL AND d.album_id<>music_albums.id);
 -- 让过期编辑器重新读取真实发生变化的曲目/专辑；完全相同的扫描不递增修订。
 UPDATE music_tracks SET revision=revision+1,updated_at=musicfs_timestamp()
 WHERE id IN (SELECT track_id FROM music_album_membership_changes WHERE source_id=NEW.id);
 UPDATE music_albums SET revision=revision+1 WHERE id IN (
  SELECT album_id FROM music_album_membership_changes WHERE source_id=NEW.id);
 INSERT INTO music_album_source_refs(album_id,source_id,origin_id,position)
 SELECT d.album_id,d.id,'tag',0 FROM music_album_source_destinations d WHERE d.id=NEW.id
 ON CONFLICT(album_id,origin_id,source_id) DO NOTHING;
 DELETE FROM music_album_source_refs WHERE source_id=NEW.id AND origin_id='tag' AND NOT EXISTS(
  SELECT 1 FROM music_album_source_destinations d WHERE d.id=NEW.id AND d.album_id=music_album_source_refs.album_id);

 INSERT INTO music_album_source_tag_history(owner,source_id,tag_name,album_id)
 SELECT c.owner,c.id,c.album,r.album_id FROM music_source_album_choices c JOIN music_album_source_refs r ON r.source_id=c.id AND r.origin_id='tag'
 WHERE c.id=NEW.id AND c.override_id IS NULL
 ON CONFLICT(owner,source_id) DO UPDATE SET tag_name=excluded.tag_name,album_id=excluded.album_id
 WHERE music_album_source_tag_history.tag_name<>excluded.tag_name OR music_album_source_tag_history.album_id<>excluded.album_id;
 DELETE FROM music_album_source_tag_history WHERE source_id=NEW.id AND NOT EXISTS(
  SELECT 1 FROM music_source_album_choices c WHERE c.id=NEW.id AND c.override_id IS NULL);
 INSERT INTO music_refresh_metadata SELECT track_id FROM music_observed_tracks WHERE id=NEW.id;
 RETURN NEW;
END;
$$;

-- 发行号可能晚于其他字段；单独新增、更正和暂缺编号都重新投影。
CREATE OR REPLACE FUNCTION musicfs_observation_metadata(document text) RETURNS jsonb
LANGUAGE sql IMMUTABLE STRICT PARALLEL SAFE AS $$
 SELECT jsonb_object_agg(key,value) FILTER (WHERE key IN ('title','displayName','artists','album','genre','year','albumRelease'))
 FROM jsonb_each(CASE WHEN jsonb_typeof(musicfs_parse_json(document))='object'
                      THEN musicfs_parse_json(document) ELSE '{}'::jsonb END)
$$;

-- 路径可被另一首歌替换；只有原始曲名/署名相容，自动历史才可延续。显式逐源覆盖独立保存。
CREATE FUNCTION music_forget_replaced_album_source_fn() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE before_doc jsonb := musicfs_parse_json(OLD.document); after_doc jsonb := musicfs_parse_json(NEW.document);
 before_artists jsonb := CASE WHEN jsonb_typeof(before_doc->'artists')='array' THEN before_doc->'artists' ELSE '[]'::jsonb END;
 after_artists jsonb := CASE WHEN jsonb_typeof(after_doc->'artists')='array' THEN after_doc->'artists' ELSE '[]'::jsonb END;
BEGIN
 IF (nullif(trim(before_doc->>'title'),'') IS NOT NULL AND nullif(trim(after_doc->>'title'),'') IS NOT NULL
     AND lower(trim(before_doc->>'title'))<>lower(trim(after_doc->>'title')))
  OR (EXISTS(SELECT 1 FROM jsonb_array_elements(before_artists) b WHERE jsonb_typeof(b.value)='string' AND trim(b.value #>> '{}')<>'')
   AND EXISTS(SELECT 1 FROM jsonb_array_elements(after_artists) n WHERE jsonb_typeof(n.value)='string' AND trim(n.value #>> '{}')<>'')
   AND NOT EXISTS(SELECT 1 FROM jsonb_array_elements(before_artists) b,jsonb_array_elements(after_artists) n
    WHERE jsonb_typeof(b.value)='string' AND jsonb_typeof(n.value)='string' AND trim(b.value #>> '{}')<>''
    AND lower(trim(b.value #>> '{}'))=lower(trim(n.value #>> '{}')))) THEN
  DELETE FROM music_album_source_tag_history WHERE owner=OLD.owner AND source_id=OLD.id;
 END IF;
 RETURN NEW;
END;
$$;
CREATE TRIGGER music_forget_replaced_album_source BEFORE UPDATE OF document ON tracks FOR EACH ROW
 WHEN(OLD.document IS DISTINCT FROM NEW.document) EXECUTE FUNCTION music_forget_replaced_album_source_fn();
-- migration: 006_single_library.sql
-- 移除与旧登录关联的临时播放回执，保留播放历史和歌单。
DELETE FROM idempotency WHERE route LIKE 'playback/%';
ALTER TABLE playback_sessions DROP COLUMN auth_session;
ALTER TABLE playback_sessions DROP COLUMN user_id;

-- 推荐页自身的 scope 已绑定来源和平台账号，原有页与顺序都保留。
DROP INDEX recommendation_page_history;
ALTER TABLE recommendation_pages DROP COLUMN owner_id;
CREATE INDEX recommendation_page_history ON recommendation_pages(scope, id DESC);
DROP TABLE auth_sessions;
DROP TABLE personal_profiles;
DROP TABLE users;
DROP FUNCTION music_new_user_playlists_fn();

-- 无独立设置的曲库沿用已有来源插件偏好，重复时优先曲库现值、再选最新修订。
INSERT INTO plugin_settings(owner,plugin_id,revision,document)
SELECT 'admin',plugin_id,revision,document FROM (
    SELECT plugin_id,revision,document,
           row_number() OVER (PARTITION BY plugin_id ORDER BY revision DESC,owner) AS priority
    FROM plugin_settings WHERE owner NOT IN ('admin','__musicfs_system__')
) preferences WHERE priority=1
ON CONFLICT(owner,plugin_id) DO NOTHING;
DELETE FROM plugin_settings WHERE owner NOT IN ('admin','__musicfs_system__');
-- 音效由播放器保存与执行；删除旧部署音效参数。
DELETE FROM plugin_settings WHERE plugin_id IN ('musicfs.dsp.pipeline','musicfs.dsp.global');

-- 旧缓存可能带有服务端音效，保留原始音源，播放时按新传输配置重建。
DELETE FROM processed_cache;
DROP INDEX processed_cache_owner;
ALTER TABLE processed_cache DROP COLUMN owner;
CREATE INDEX processed_cache_recent ON processed_cache(last_used_at);
-- migration: 007_task_controls.sql
-- 控制意图与执行状态分开保存，保留已移除记录的幂等键和分页游标。
ALTER TABLE jobs ADD COLUMN queue_control TEXT NOT NULL DEFAULT '' CHECK(queue_control IN ('','pause','deleted'));
ALTER TABLE library_operations ADD COLUMN queue_control TEXT NOT NULL DEFAULT '' CHECK(queue_control IN ('','pause','cancel','deleted'));
ALTER TABLE library_operations ADD COLUMN album_plan TEXT;
-- migration: 008_playlist_link_matching.sql
-- 按平台曲目标签索引候选，跨重启保存尚待核实的作曲署名。
ALTER TABLE playlist_link_additions ADD COLUMN composer_match TEXT CHECK(composer_match IS NULL OR musicfs_json_valid(composer_match));
-- 索引重建使用受限的 search_path；在迁移时绑定被调用的路径函数。
CREATE OR REPLACE FUNCTION musicfs_json_text(doc text, path text) RETURNS text
LANGUAGE sql IMMUTABLE STRICT PARALLEL SAFE
RETURN (SELECT CASE v WHEN 'true'::jsonb THEN '1' WHEN 'false'::jsonb THEN '0' ELSE v #>> '{}' END
        FROM (SELECT doc::jsonb #> musicfs_json_path(path) AS v) input);
CREATE INDEX tracks_online_playlist_title ON tracks(owner,lower(trim(musicfs_json_text(document,'$.title')) COLLATE "C"))
 WHERE root_id='online-audio' AND path='';
-- migration: 009_playlist_added_order.sql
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
