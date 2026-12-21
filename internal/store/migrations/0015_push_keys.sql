-- The push relay: each native device's X25519
-- public key, which alerts are sealed to, and its key id. Old app builds
-- send none and get only silent pushes.
ALTER TABLE apns_devices ADD COLUMN push_key BLOB;
ALTER TABLE apns_devices ADD COLUMN push_key_id TEXT;
