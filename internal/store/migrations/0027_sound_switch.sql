-- Sound redesign: the web's one "Sound processing" switch and the shared
-- "Skip silences" toggle replace the old tile fields as what selects audio.
-- Per show they live in two nullable columns (NULL = follow the person's
-- default); the defaults are settings.sound_processing and
-- settings.skip_silences. The old settings.audio and subscriptions.audio
-- stay (old native builds still read them); nothing here changes them.
--
-- The mapping uses the player tiles (docs/api.md, "Player tiles"): Voice
-- (denoise not off, clarity or deess), Hum (hum not off), Bass (rumble >=
-- 120), Level (loudness not 0, or compress) and Mono. Any tile on means
-- processing on; trim becomes skip_silences. Missing fields take the old
-- server defaults (hum auto, rumble 80, denoise afftdn, clarity, deess,
-- loudness -16; compress, mono and trim off), so a person without
-- settings.audio gets processing on and Skip silences off, and
-- skip_silences equals everyone's old effective trim.
ALTER TABLE subscriptions ADD COLUMN sound_processing INTEGER;
ALTER TABLE subscriptions ADD COLUMN skip_silences INTEGER;

-- Per show: only an override that sets a processing field gets a
-- sound_processing value; it is the tiles of what the person heard on that
-- show (override, then their default, then the server's), so nothing flips.
-- skip_silences only where the override sets trim.
UPDATE subscriptions SET
  sound_processing = CASE
    WHEN json_type(subscriptions.audio, '$.hum') IS NULL AND json_type(subscriptions.audio, '$.rumble') IS NULL
      AND json_type(subscriptions.audio, '$.denoise') IS NULL AND json_type(subscriptions.audio, '$.clarity') IS NULL
      AND json_type(subscriptions.audio, '$.deess') IS NULL AND json_type(subscriptions.audio, '$.compress') IS NULL
      AND json_type(subscriptions.audio, '$.loudness') IS NULL AND json_type(subscriptions.audio, '$.mono') IS NULL
      THEN NULL
    WHEN coalesce(json_extract(subscriptions.audio, '$.denoise'), CASE WHEN json_valid(u.settings) THEN json_extract(u.settings, '$.audio.denoise') END, 'afftdn') NOT IN ('off', '')
      OR coalesce(json_extract(subscriptions.audio, '$.clarity'), CASE WHEN json_valid(u.settings) THEN json_extract(u.settings, '$.audio.clarity') END, 1)
      OR coalesce(json_extract(subscriptions.audio, '$.deess'), CASE WHEN json_valid(u.settings) THEN json_extract(u.settings, '$.audio.deess') END, 1)
      OR coalesce(json_extract(subscriptions.audio, '$.hum'), CASE WHEN json_valid(u.settings) THEN json_extract(u.settings, '$.audio.hum') END, 'auto') NOT IN ('off', '')
      OR coalesce(json_extract(subscriptions.audio, '$.rumble'), CASE WHEN json_valid(u.settings) THEN json_extract(u.settings, '$.audio.rumble') END, 80) >= 120
      OR coalesce(json_extract(subscriptions.audio, '$.loudness'), CASE WHEN json_valid(u.settings) THEN json_extract(u.settings, '$.audio.loudness') END, -16) != 0
      OR coalesce(json_extract(subscriptions.audio, '$.compress'), CASE WHEN json_valid(u.settings) THEN json_extract(u.settings, '$.audio.compress') END, 0)
      OR coalesce(json_extract(subscriptions.audio, '$.mono'), CASE WHEN json_valid(u.settings) THEN json_extract(u.settings, '$.audio.mono') END, 0)
      THEN 1 ELSE 0 END,
  skip_silences = CASE
    WHEN coalesce(json_type(subscriptions.audio, '$.trim'), 'null') = 'null' THEN NULL
    WHEN json_extract(subscriptions.audio, '$.trim') THEN 1 ELSE 0 END
FROM users u
WHERE u.id = subscriptions.user_id
  AND CASE WHEN json_valid(subscriptions.audio) THEN json_type(subscriptions.audio) END = 'object';

-- Defaults: every person gets both keys, from settings.audio or the old
-- server defaults.
UPDATE users SET settings = json_set(settings,
  '$.sound_processing', json(CASE WHEN
      coalesce(json_extract(settings, '$.audio.denoise'), 'afftdn') NOT IN ('off', '')
      OR coalesce(json_extract(settings, '$.audio.clarity'), 1)
      OR coalesce(json_extract(settings, '$.audio.deess'), 1)
      OR coalesce(json_extract(settings, '$.audio.hum'), 'auto') NOT IN ('off', '')
      OR coalesce(json_extract(settings, '$.audio.rumble'), 80) >= 120
      OR coalesce(json_extract(settings, '$.audio.loudness'), -16) != 0
      OR coalesce(json_extract(settings, '$.audio.compress'), 0)
      OR coalesce(json_extract(settings, '$.audio.mono'), 0)
    THEN 'true' ELSE 'false' END),
  '$.skip_silences', json(CASE WHEN coalesce(json_extract(settings, '$.audio.trim'), 0) THEN 'true' ELSE 'false' END))
WHERE CASE WHEN json_valid(settings) THEN json_type(settings) END = 'object'
  AND json_type(settings, '$.sound_processing') IS NULL AND json_type(settings, '$.skip_silences') IS NULL;

-- Their per-key stamps (settings_patch: the latest change of each key
-- wins) are those of the audio settings they come from, so a change a
-- device made later still wins and an older one still loses. A person who
-- never changed audio settings gets no stamp: any change wins.
UPDATE users SET settings_times = json_set(settings_times,
  '$."sound_processing"', (SELECT max(CAST(value AS INTEGER)) FROM json_each(users.settings_times) WHERE key = 'audio' OR key LIKE 'audio.%'),
  '$."skip_silences"', (SELECT max(CAST(value AS INTEGER)) FROM json_each(users.settings_times) WHERE key = 'audio' OR key LIKE 'audio.%'))
WHERE CASE WHEN json_valid(settings_times) THEN json_type(settings_times) END = 'object'
  AND coalesce((SELECT max(CAST(value AS INTEGER)) FROM json_each(users.settings_times) WHERE key = 'audio' OR key LIKE 'audio.%'), 0) > 0;
