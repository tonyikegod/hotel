-- Room power that anybody can use, and that is safe to leave alone (#272).

-- Equipment that must never be switched off from here: a fridge, a fire
-- alarm, medical equipment. Those named so already are protected at once.
ALTER TABLE power_devices ADD COLUMN must_stay_on INTEGER NOT NULL DEFAULT 0;
UPDATE power_devices SET must_stay_on = 1, auto = 0 WHERE lower(name) LIKE '%fire alarm%' OR lower(name) LIKE '%smoke%' OR lower(name) LIKE '%emergency%'
  OR lower(name) LIKE '%medical%' OR lower(name) LIKE '%oxygen%' OR lower(name) LIKE '%fridge%' OR lower(name) LIKE '%freezer%';
UPDATE power_schedules SET enabled = 0 WHERE device_id IN (SELECT id FROM power_devices WHERE must_stay_on = 1);

-- Minutes after a guest leaves, minutes of cleaning power, and the price of
-- a unit of electricity (kobo a kWh, 0: not given). 0 minutes: the hotel
-- PC's own setting.
ALTER TABLE power_settings ADD COLUMN off_after_min INTEGER NOT NULL DEFAULT 0;
ALTER TABLE power_settings ADD COLUMN cleaning_min INTEGER NOT NULL DEFAULT 0;
ALTER TABLE power_settings ADD COLUMN price_kobo INTEGER NOT NULL DEFAULT 0;
-- Since when many devices have been silent together; '' when they are not.
ALTER TABLE power_settings ADD COLUMN many_since TEXT NOT NULL DEFAULT '';
