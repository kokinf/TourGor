\set ON_ERROR_STOP on
BEGIN;
DO $$ BEGIN
 IF current_database() <> 'tourgor_load' OR (SELECT count(*) FROM users) <> 1
 OR NOT EXISTS(SELECT 1 FROM users WHERE email='load.manager@synthetic.test' AND role='manager')
 OR EXISTS(SELECT 1 FROM tours) OR EXISTS(SELECT 1 FROM bookings) THEN
  RAISE EXCEPTION 'load fixture requires its dedicated empty database and synthetic manager';
 END IF;
END $$;
CREATE TEMP TABLE load_people AS SELECT n,uuid_generate_v4() user_id,uuid_generate_v4() passenger_id FROM generate_series(1,200) n;
-- One explicitly generated fixture credential, as in seed-dev; never production accounts.
INSERT INTO users(id,email,password_hash,full_name,role)
 SELECT p.user_id,'load.client.'||p.n||'@synthetic.test',u.password_hash,'Синтетический клиент '||p.n,'client'
 FROM load_people p CROSS JOIN users u WHERE u.email='load.manager@synthetic.test';
INSERT INTO passengers(id,user_id,full_name,birth_date,citizenship)
 SELECT passenger_id,user_id,'Синтетический пассажир '||n,'2000-01-01','Россия' FROM load_people;
CREATE TEMP TABLE load_tours AS SELECT n,uuid_generate_v4() id FROM generate_series(1,1000) n;
INSERT INTO tours(id,title,description,country,city,price,tour_type,image_url)
 SELECT id,'Синтетический маршрут '||n,'Только нагрузочная проверка TourGor. Не туристическое предложение.','Россия','Город '||(n%20),0,
 (ARRAY['beach','excursion','ski'])[1+n%3],'/static/images/tour-placeholder.svg' FROM load_tours;
CREATE TEMP TABLE load_departures AS SELECT n,uuid_generate_v4() id,1+(n-1)%1000 tour_n FROM generate_series(1,5000) n;
INSERT INTO tour_departures(id,tour_id,starts_on,ends_on,capacity,unit_price_minor)
 SELECT d.id,t.id,(now() AT TIME ZONE 'Europe/Moscow')::date+30+d.n%300,(now() AT TIME ZONE 'Europe/Moscow')::date+33+d.n%300,100,100000+d.n*1000
 FROM load_departures d JOIN load_tours t ON t.n=d.tour_n;
CREATE TEMP TABLE load_bookings AS SELECT n,uuid_generate_v4() id,1+(n-1)%5000 departure_n,1+(n-1)%200 person_n FROM generate_series(1,10000) n;
INSERT INTO bookings(id,user_id,tour_id,departure_id,status,booking_date,travel_start,travel_end,adults,children,unit_price_minor,total_price_minor,currency,tour_title,is_legacy)
 SELECT b.id,p.user_id,d.tour_id,d.id,(ARRAY['pending','confirmed','rejected','cancelled'])[1+b.n%4],
 now()-b.n*interval '1 minute',d.starts_on,d.ends_on,1,0,d.unit_price_minor,d.unit_price_minor,'RUB',t.title,false
 FROM load_bookings b JOIN load_people p ON p.n=b.person_n JOIN load_departures ld ON ld.n=b.departure_n
 JOIN tour_departures d ON d.id=ld.id JOIN tours t ON t.id=d.tour_id;
INSERT INTO booking_passengers(booking_id,passenger_id,full_name,birth_date,citizenship)
 SELECT b.id,p.id,p.full_name,p.birth_date,p.citizenship FROM load_bookings b JOIN load_people lp ON lp.n=b.person_n JOIN passengers p ON p.id=lp.passenger_id;
INSERT INTO booking_events(booking_id,actor_id,to_status,created_at)
 SELECT id,user_id,'pending',booking_date AT TIME ZONE 'UTC' FROM bookings;
INSERT INTO booking_events(booking_id,actor_id,from_status,to_status,reason,created_at)
 SELECT b.id,u.id,'pending',b.status,CASE WHEN b.status IN ('rejected','cancelled') THEN 'Синтетическая причина нагрузочного стенда' END,
 (b.booking_date AT TIME ZONE 'UTC')+interval '1 second'
 FROM bookings b CROSS JOIN users u WHERE u.email='load.manager@synthetic.test' AND b.status<>'pending';
UPDATE tour_departures d SET confirmed_places=(SELECT count(*) FROM bookings b WHERE b.departure_id=d.id AND b.status='confirmed');
DO $$ BEGIN
 IF (SELECT count(*) FROM tours)<>1000 OR (SELECT count(*) FROM tour_departures)<>5000 OR (SELECT count(*) FROM bookings)<>10000
 OR (SELECT sum(confirmed_places) FROM tour_departures)<>(SELECT count(*) FROM bookings WHERE status='confirmed')
 OR (SELECT count(*) FROM booking_passengers)<>10000 THEN RAISE EXCEPTION 'incomplete load fixture'; END IF;
END $$;
COMMIT;
ANALYZE;
SELECT json_build_object('tours',(SELECT count(*) FROM tours),'departures',(SELECT count(*) FROM tour_departures),'bookings',(SELECT count(*) FROM bookings),'events',(SELECT count(*) FROM booking_events),'confirmed_places',(SELECT sum(confirmed_places) FROM tour_departures));
