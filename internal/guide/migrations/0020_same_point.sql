-- How many hotels were given the very same point (T233).
CREATE INDEX pins_at ON pins (lat_e6, lng_e6, hotel_id) WHERE status != 'rejected';
