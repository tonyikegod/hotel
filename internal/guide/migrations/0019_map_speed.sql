-- The map's screens count every hotel by place, state and position (T232).
-- With these they read a narrow list instead of every full record, which
-- also holds the source's text, rooms and facilities.
CREATE INDEX hotels_map ON hotels (lifecycle, state, address_ok, lat_e6, lng_e6, pin_precision, pin_stale, tenant_id, city);
CREATE INDEX pins_map ON pins (hotel_id, status, lat_e6, lng_e6, precision, class, street_ok, decided_at);
-- Finding a landmark by its name.
CREATE INDEX map_places_name ON map_places (hotel, name_key, kind, lat_e6, lng_e6);
