UPDATE lines
SET last_served_by = ''
WHERE last_served_by <> '';
