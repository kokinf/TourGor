-- Run only after stopping the application and restoring a compatible binary.
DROP TRIGGER users_revoke_sessions ON users;
DROP FUNCTION revoke_changed_user_sessions();
DROP TABLE sessions;
ALTER TABLE users DROP COLUMN is_active;
DROP INDEX users_email_normalized_key;
ALTER TABLE users DROP COLUMN email_normalized;
