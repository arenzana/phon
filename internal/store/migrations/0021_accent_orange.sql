-- Vermilion (#C23A22) becomes Orange (#E0561E).
UPDATE users SET accent = '#E0561E' WHERE upper(accent) = '#C23A22';
