-- Facilities guests can filter by (T83). The sources write them in many ways
-- ("Wi-Fi", "Free internet"), so each one is a bit worked out here from the
-- hotel's own list. The order is Facilities in facilities.go.
ALTER TABLE hotels ADD COLUMN facilities INTEGER NOT NULL DEFAULT 0;
CREATE VIEW hotel_facilities AS SELECT id,
 1*(a LIKE '%wifi%' OR a LIKE '%wi-fi%' OR a LIKE '%wi fi%' OR a LIKE '%internet%' OR a LIKE '%wireless%')
 +2*(a LIKE '%swimming%' OR a LIKE '%"pool"%' OR a LIKE '%outdoor pool%' OR a LIKE '%indoor pool%')
 +4*(a LIKE '%parking%' OR a LIKE '%car park%')
 +8*(a LIKE '%restaurant%')
 +16*(a LIKE '%"bar"%' OR a LIKE '% bar"%' OR a LIKE '%"bar %' OR a LIKE '%"bar/%' OR a LIKE '%/bar"%')
 +32*(a LIKE '%gym%' OR a LIKE '%fitness%')
 +64*(a LIKE '%air con%' OR a LIKE '%air-con%' OR a LIKE '%aircon%')
 +128*(a LIKE '%generator%' OR a LIKE '%inverter%' OR a LIKE '%24-hour power%' OR a LIKE '%24 hour power%' OR a LIKE '%24 hours power%' OR a LIKE '%24hrs power%'
   OR a LIKE '%24/7 power%' OR a LIKE '%24-hour electricity%' OR a LIKE '%24 hour electricity%' OR a LIKE '%24 hours electricity%' OR a LIKE '%24/7 electricity%'
   OR a LIKE '%power supply%' OR a LIKE '%constant power%' OR a LIKE '%standby power%')
 +256*(a LIKE '%event%' OR a LIKE '%conference%' OR a LIKE '%meeting%' OR a LIKE '%banquet%')
 AS bits FROM (SELECT id, amenities AS a FROM hotels);
UPDATE hotels SET facilities=(SELECT bits FROM hotel_facilities f WHERE f.id=hotels.id) WHERE amenities!='[]';
CREATE TRIGGER hotels_facilities_new AFTER INSERT ON hotels WHEN new.amenities!='[]' BEGIN
 UPDATE hotels SET facilities=(SELECT bits FROM hotel_facilities f WHERE f.id=new.id) WHERE id=new.id;
END;
CREATE TRIGGER hotels_facilities_change AFTER UPDATE OF amenities ON hotels WHEN new.amenities!=old.amenities BEGIN
 UPDATE hotels SET facilities=(SELECT bits FROM hotel_facilities f WHERE f.id=new.id) WHERE id=new.id;
END;
