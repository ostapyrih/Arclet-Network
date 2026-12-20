-- A UI label from owner sync, not device attestation or authorization data.
ALTER TABLE consoles ADD COLUMN emulator boolean NOT NULL DEFAULT false;
