-- Search also knows the state and the LGA (T84): "palm court lagos" finds a
-- hotel whose address never says Lagos.
DROP TRIGGER hotels_new;
DROP TRIGGER hotels_reword;
CREATE TRIGGER hotels_new AFTER INSERT ON hotels BEGIN
 UPDATE hotels SET find_key=new.name_key||' '||lower(new.city||' '||new.address||' '||new.lga||' '||CASE new.state WHEN 'FCT' THEN 'abuja fct' ELSE new.state END),
  thin=15-8*(new.cover!='')-4*(new.room_names!='')-(new.phone!='')-(new.address_ok AND 1)-(new.lat_e6 IS NOT NULL) WHERE id=new.id;
 INSERT INTO hotels_words(rowid,words) VALUES(new.id,new.name_key||' '||new.city||' '||new.address||' '||new.lga||' '||CASE new.state WHEN 'FCT' THEN 'abuja fct' ELSE new.state END);
END;
CREATE TRIGGER hotels_reword AFTER UPDATE OF name_key,city,address,lga,state ON hotels
 WHEN new.name_key!=old.name_key OR new.city!=old.city OR new.address!=old.address OR new.lga!=old.lga OR new.state!=old.state BEGIN
 UPDATE hotels SET find_key=new.name_key||' '||lower(new.city||' '||new.address||' '||new.lga||' '||CASE new.state WHEN 'FCT' THEN 'abuja fct' ELSE new.state END) WHERE id=new.id;
 UPDATE hotels_words SET words=new.name_key||' '||new.city||' '||new.address||' '||new.lga||' '||CASE new.state WHEN 'FCT' THEN 'abuja fct' ELSE new.state END WHERE rowid=new.id;
END;
UPDATE hotels SET find_key=name_key||' '||lower(city||' '||address||' '||lga||' '||CASE state WHEN 'FCT' THEN 'abuja fct' ELSE state END);
DELETE FROM hotels_words;
INSERT INTO hotels_words(rowid,words) SELECT id,name_key||' '||city||' '||address||' '||lga||' '||CASE state WHEN 'FCT' THEN 'abuja fct' ELSE state END FROM hotels;

-- What guests say is wrong with a listing. Only a person acts on one.
CREATE TABLE reports (
  id INTEGER PRIMARY KEY, hotel_id INTEGER NOT NULL REFERENCES hotels(id),
  why TEXT NOT NULL CHECK (why IN ('closed','contact','place','fake','photo','mine','other')),
  note TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL DEFAULT 'open' CHECK (status IN ('open','fixed','nothing')),
  answer TEXT NOT NULL DEFAULT '', decided_by TEXT NOT NULL DEFAULT '', decided_at TEXT NOT NULL DEFAULT '', created_at TEXT NOT NULL
);
CREATE INDEX reports_queue ON reports (status, id);
CREATE INDEX reports_hotel ON reports (hotel_id, status);

-- How a photo looks to the machine: -1 not looked at, 0 small or blurred, 1 good.
-- Only a hint for the person who approves it.
ALTER TABLE images ADD COLUMN clear INTEGER NOT NULL DEFAULT -1;
