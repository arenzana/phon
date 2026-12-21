-- The AI stack is fixed (design notes "Simple AI configuration"): no model choices,
-- no per-user keys, no providers but Anthropic. Parakeet is an internal
-- fallback, not a setting.
DELETE FROM ai_keys WHERE owner != 0 OR provider != 'anthropic';
DROP TABLE ai_models;
DROP TABLE ai_evals;
DELETE FROM kv WHERE key = 'ai:stt_fallback';
