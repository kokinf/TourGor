-- AUTH-01..08: compatible additions; keep users.email for legacy readers.
-- Whitespace matches Go strings.TrimSpace; normalization collisions abort the migration.
ALTER TABLE users ADD COLUMN email_normalized TEXT GENERATED ALWAYS AS
    (lower(btrim(email, E' \t\n\r\f' || chr(11) || U&'\0085\00A0\1680\2000\2001\2002\2003\2004\2005\2006\2007\2008\2009\200A\2028\2029\202F\205F\3000'))) STORED;
CREATE UNIQUE INDEX users_email_normalized_key ON users(email_normalized);
ALTER TABLE users ADD COLUMN is_active BOOLEAN NOT NULL DEFAULT true;

CREATE TABLE sessions (
    id UUID PRIMARY KEY DEFAULT uuid_generate_v4(),
    token_hash BYTEA NOT NULL UNIQUE CHECK (octet_length(token_hash) = 32),
    user_id UUID REFERENCES users(id) ON DELETE CASCADE,
    csrf_token TEXT NOT NULL CHECK (length(csrf_token) = 43),
    created_at TIMESTAMPTZ NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL CHECK (expires_at > created_at),
    revoked_at TIMESTAMPTZ
);
CREATE INDEX sessions_expires_at_idx ON sessions(expires_at);
CREATE INDEX sessions_user_id_idx ON sessions(user_id) WHERE revoked_at IS NULL;

CREATE FUNCTION revoke_changed_user_sessions() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF OLD.role IS DISTINCT FROM NEW.role OR OLD.password_hash IS DISTINCT FROM NEW.password_hash
       OR OLD.is_active IS DISTINCT FROM NEW.is_active THEN
        UPDATE sessions SET revoked_at = clock_timestamp() WHERE user_id = NEW.id AND revoked_at IS NULL;
    END IF;
    RETURN NEW;
END;
$$;
CREATE TRIGGER users_revoke_sessions AFTER UPDATE OF role, password_hash, is_active ON users
FOR EACH ROW EXECUTE FUNCTION revoke_changed_user_sessions();
