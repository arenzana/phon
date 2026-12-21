-- Wake-word protection is postponed (ducking hides the
-- word, the other treatments leave an artefact). Everyone who had it on
-- gets it off; the setting stays in the data for later.
UPDATE users SET settings = json_set(settings, '$.audio.wake', json('false'))
  WHERE json_valid(settings) AND json_extract(settings, '$.audio.wake') = 1;
UPDATE subscriptions SET audio = json_set(audio, '$.wake', json('false'))
  WHERE audio IS NOT NULL AND json_valid(audio) AND json_extract(audio, '$.wake') = 1;
