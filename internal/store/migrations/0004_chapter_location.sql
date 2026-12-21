-- Podcasting 2.0 chapter locations ("Mentioned 23:40" in the Places card): JSON, '' when none.
ALTER TABLE chapters ADD COLUMN location TEXT NOT NULL DEFAULT '';
