ALTER TABLE music_playlist_entries ADD COLUMN playback_origin TEXT
 CHECK(playback_origin IS NULL OR (playlist_id='recently-played' AND binding_id='' AND jsonb_typeof(playback_origin::jsonb)='object'));
