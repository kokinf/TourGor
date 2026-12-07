CREATE TABLE legacy_booking_reconciliations (
 booking_id uuid PRIMARY KEY REFERENCES bookings(id),
 departure_id uuid NOT NULL REFERENCES tour_departures(id),
 passenger_ids jsonb NOT NULL,
 reason text NOT NULL CHECK(char_length(reason) BETWEEN 5 AND 500),
 created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX booking_legacy_review ON bookings(tour_id,travel_start,travel_end)
 WHERE is_legacy AND status='confirmed';

CREATE FUNCTION legacy_departure_unresolved(tour uuid, starts date, ends date)
RETURNS boolean LANGUAGE sql STABLE AS $$
 SELECT EXISTS (
  SELECT 1 FROM bookings b
  WHERE b.tour_id=tour AND b.is_legacy AND b.status='confirmed'
   AND b.travel_start>(now() AT TIME ZONE 'Europe/Moscow')::date
   AND (b.travel_end<b.travel_start OR (b.travel_start<=ends AND b.travel_end>=starts))
   AND NOT EXISTS (SELECT 1 FROM legacy_booking_reconciliations r
    WHERE r.booking_id=b.id AND r.departure_id=b.departure_id)
 )
$$;

-- Preserve every booking; only publication of affected departures is stopped.
WITH blocked AS (
 UPDATE tour_departures d SET is_active=false,version=version+1,updated_at=now()
 WHERE d.is_active AND legacy_departure_unresolved(d.tour_id,d.starts_on,d.ends_on)
 RETURNING id
)
INSERT INTO audit_events(action,entity_type,entity_id,reason)
 SELECT 'migration.departure_blocked','departure',id,'MIG-05: legacy reconciliation required' FROM blocked;

CREATE FUNCTION guard_legacy_departure_publication() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF NEW.is_active AND legacy_departure_unresolved(NEW.tour_id,NEW.starts_on,NEW.ends_on) THEN
  RAISE EXCEPTION 'legacy reconciliation required'
   USING ERRCODE='23514',CONSTRAINT='legacy_reconciliation_required';
 END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER departure_legacy_publication BEFORE INSERT OR UPDATE OF is_active,starts_on,ends_on,tour_id
 ON tour_departures FOR EACH ROW EXECUTE FUNCTION guard_legacy_departure_publication();
