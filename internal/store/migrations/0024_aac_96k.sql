-- The AAC default rose from 64k to 96k (64k cut at 12 kHz and left audible
-- holes above 4 kHz). Clients used to copy the old defaults into the
-- settings they saved, so a stored "aac" + "64k" is almost always that copy,
-- not a choice: drop both, so the new default applies. Anyone can pick 64k
-- again in Settings › Audio.
UPDATE users SET settings = json_remove(settings, '$.audio.codec', '$.audio.bitrate')
  WHERE json_valid(settings) AND json_extract(settings, '$.audio.codec') = 'aac'
    AND json_extract(settings, '$.audio.bitrate') = '64k';
UPDATE subscriptions SET audio = json_remove(audio, '$.codec', '$.bitrate')
  WHERE audio IS NOT NULL AND json_valid(audio) AND json_extract(audio, '$.codec') = 'aac'
    AND json_extract(audio, '$.bitrate') = '64k';
