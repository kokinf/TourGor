-- Existing records remain readable as legacy; publication requires real departures.
UPDATE users SET is_active=false WHERE email_normalized='admin@tourgor.ru'
 AND password_hash='$2a$12$aJKdRJ2VMQTyWJhUZ1d8OO/ROGhxt.IVE6CynafPi5nMVVk/X6Iz6';
ALTER TABLE users ADD COLUMN updated_at timestamptz NOT NULL DEFAULT now();
CREATE TABLE user_permissions(user_id uuid REFERENCES users(id), permission text CHECK(permission='documents.read_all'), PRIMARY KEY(user_id,permission));
CREATE FUNCTION revoke_document_permission() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF NEW.role <> 'admin' THEN DELETE FROM user_permissions WHERE user_id=NEW.id; END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER user_document_permission AFTER UPDATE OF role ON users FOR EACH ROW EXECUTE FUNCTION revoke_document_permission();
CREATE TABLE audit_events(id uuid PRIMARY KEY DEFAULT uuid_generate_v4(),actor_id uuid REFERENCES users(id),action text NOT NULL,entity_type text NOT NULL,entity_id uuid,summary jsonb NOT NULL DEFAULT '{}',reason text,request_id text,created_at timestamptz NOT NULL DEFAULT now());
CREATE INDEX audit_time ON audit_events(created_at DESC,id);
ALTER TABLE tours ADD COLUMN included jsonb NOT NULL DEFAULT '[]', ADD COLUMN excluded jsonb NOT NULL DEFAULT '[]', ADD COLUMN archived_at timestamptz, ADD COLUMN updated_at timestamptz NOT NULL DEFAULT now();
CREATE TABLE tour_departures(
 id uuid PRIMARY KEY DEFAULT uuid_generate_v4(),tour_id uuid NOT NULL REFERENCES tours(id),
 starts_on date NOT NULL,ends_on date NOT NULL,capacity integer NOT NULL CHECK(capacity>=0),
 confirmed_places integer NOT NULL DEFAULT 0 CHECK(confirmed_places>=0 AND confirmed_places<=capacity),
 unit_price_minor bigint NOT NULL CHECK(unit_price_minor BETWEEN 1 AND 10000000000),
 currency text NOT NULL DEFAULT 'RUB' CHECK(currency='RUB'),is_active boolean NOT NULL DEFAULT true,
 version bigint NOT NULL DEFAULT 1,created_at timestamptz NOT NULL DEFAULT now(),updated_at timestamptz NOT NULL DEFAULT now(),CHECK(ends_on>=starts_on));
CREATE INDEX departure_tour_date ON tour_departures(tour_id,starts_on,id);
CREATE INDEX departure_public_date ON tour_departures(starts_on,id) WHERE is_active;
ALTER TABLE passengers ADD COLUMN deleted_at timestamptz, ADD COLUMN updated_at timestamptz NOT NULL DEFAULT now();
CREATE INDEX passenger_owner ON passengers(user_id) WHERE deleted_at IS NULL;
ALTER TABLE documents ALTER COLUMN file_path DROP NOT NULL, ALTER COLUMN file_name DROP NOT NULL,
 ADD COLUMN storage_key text UNIQUE, ADD COLUMN original_filename text,
 ADD COLUMN mime_type text,ADD COLUMN size_bytes bigint CHECK(size_bytes>0),
 ADD COLUMN state text NOT NULL DEFAULT 'unavailable' CHECK(state IN ('active','deleted','unavailable')),
 ADD COLUMN deleted_at timestamptz;
CREATE INDEX document_passenger ON documents(passenger_id) WHERE state='active';
CREATE TABLE file_cleanup_jobs(storage_key text PRIMARY KEY, attempts integer NOT NULL DEFAULT 0,next_attempt_at timestamptz NOT NULL DEFAULT now(),last_error_code text,created_at timestamptz NOT NULL DEFAULT now());
CREATE SEQUENCE booking_number_seq START 10001;
ALTER TABLE bookings ADD COLUMN public_number bigint NOT NULL DEFAULT nextval('booking_number_seq') UNIQUE,
 ADD COLUMN departure_id uuid REFERENCES tour_departures(id),ADD COLUMN unit_price_minor bigint,
 ADD COLUMN total_price_minor bigint,ADD COLUMN currency text CHECK(currency='RUB'),
 ADD COLUMN tour_title text, ADD COLUMN is_legacy boolean NOT NULL DEFAULT true,
 ADD COLUMN version bigint NOT NULL DEFAULT 1,ADD COLUMN updated_at timestamptz NOT NULL DEFAULT now(),
 ADD CONSTRAINT booking_group CHECK(adults BETWEEN 1 AND 10 AND children BETWEEN 0 AND 9 AND adults+children<=10) NOT VALID,
 ADD CONSTRAINT booking_snapshots CHECK(is_legacy OR (departure_id IS NOT NULL AND unit_price_minor BETWEEN 1 AND 10000000000 AND total_price_minor=unit_price_minor*(adults+children) AND currency='RUB' AND tour_title IS NOT NULL));
UPDATE bookings b SET tour_title=t.title FROM tours t WHERE b.tour_id=t.id;
CREATE INDEX booking_owner_status ON bookings(user_id,status);
CREATE INDEX booking_departure ON bookings(departure_id);
CREATE TABLE booking_passengers(booking_id uuid REFERENCES bookings(id),passenger_id uuid REFERENCES passengers(id),full_name text NOT NULL,birth_date date NOT NULL,citizenship text NOT NULL,PRIMARY KEY(booking_id,passenger_id));
CREATE TABLE booking_events(id uuid PRIMARY KEY DEFAULT uuid_generate_v4(),booking_id uuid NOT NULL REFERENCES bookings(id),actor_id uuid NOT NULL REFERENCES users(id),from_status text,to_status text NOT NULL CHECK(to_status IN ('pending','confirmed','rejected','cancelled')),reason text,created_at timestamptz NOT NULL DEFAULT now());
CREATE INDEX booking_event_history ON booking_events(booking_id,created_at,id);
CREATE TABLE booking_quotes(id uuid PRIMARY KEY,user_id uuid NOT NULL REFERENCES users(id),departure_id uuid NOT NULL REFERENCES tour_departures(id),adults integer NOT NULL,children integer NOT NULL,passenger_ids jsonb NOT NULL,unit_price_minor bigint NOT NULL,expires_at timestamptz NOT NULL);
CREATE INDEX quote_expiry ON booking_quotes(expires_at);
CREATE TABLE idempotency_keys(user_id uuid REFERENCES users(id),operation text NOT NULL,key uuid NOT NULL,request_hash text NOT NULL,resource_id uuid NOT NULL REFERENCES bookings(id),created_at timestamptz NOT NULL DEFAULT now(),expires_at timestamptz NOT NULL,PRIMARY KEY(user_id,operation,key));
