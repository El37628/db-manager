-- Phase 5 write-mode identity columns on connection profiles.
-- Write credentials remain strictly separate from read-only exploration credentials
-- and are encrypted independently with distinct AES-256-GCM AAD.

ALTER TABLE connection_profiles ADD COLUMN write_username TEXT NOT NULL DEFAULT '';
ALTER TABLE connection_profiles ADD COLUMN write_encrypted_secret BLOB;
ALTER TABLE connection_profiles ADD COLUMN write_secret_nonce BLOB;
ALTER TABLE connection_profiles ADD COLUMN write_key_version INTEGER NOT NULL DEFAULT 1;
