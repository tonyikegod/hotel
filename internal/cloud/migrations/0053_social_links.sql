-- The hotel's own social pages, shown on its booking page (T239): JSON such
-- as {"facebook":"https://www.facebook.com/firsthotel"}. Kept on the VPS only,
-- like the rest of the page.
ALTER TABLE public_pages ADD COLUMN social TEXT NOT NULL DEFAULT '{}';
