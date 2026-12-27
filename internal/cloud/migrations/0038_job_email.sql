-- T151: while SMS isn't set up, a job seeker confirms an email address
-- instead of the phone. email is '' when the phone itself was checked by SMS,
-- as for every post made before. It is never shown to hotels or the public.
ALTER TABLE job_seekers ADD COLUMN email TEXT NOT NULL DEFAULT '';
CREATE UNIQUE INDEX job_seekers_email ON job_seekers(email) WHERE email!='';
ALTER TABLE job_codes ADD COLUMN email TEXT NOT NULL DEFAULT ''; -- where the code went; '' = the phone
CREATE INDEX job_codes_email ON job_codes(email, created_at) WHERE email!='';
