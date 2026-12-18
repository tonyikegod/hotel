-- The owner's offer (T83): a hotel's first year is free. New hotels only, and
-- only where the trial was still the first setting of 30 days: a hotel's own
-- end date, once given, never moves by itself.
UPDATE billing_settings SET trial_days = 365 WHERE id = 1 AND trial_days = 30;
