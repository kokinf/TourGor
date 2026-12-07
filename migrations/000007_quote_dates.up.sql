-- Existing quotes have no historical dates and must be renewed, never backfilled.
ALTER TABLE booking_quotes ADD COLUMN starts_on date, ADD COLUMN ends_on date;
ALTER TABLE booking_quotes ADD CONSTRAINT quote_dates CHECK (
 (starts_on IS NULL AND ends_on IS NULL) OR
 (starts_on IS NOT NULL AND ends_on IS NOT NULL AND ends_on >= starts_on)
);
