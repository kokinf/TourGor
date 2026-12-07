-- CHECK accepts NULL, so every required snapshot value must be explicit.
ALTER TABLE bookings DROP CONSTRAINT booking_snapshots;
ALTER TABLE bookings ADD CONSTRAINT booking_snapshots CHECK (
 is_legacy OR (
  departure_id IS NOT NULL AND
  unit_price_minor IS NOT NULL AND unit_price_minor BETWEEN 1 AND 10000000000 AND
  total_price_minor IS NOT NULL AND total_price_minor=unit_price_minor*(adults+children) AND
  currency IS NOT NULL AND currency='RUB' AND tour_title IS NOT NULL
 )
);
