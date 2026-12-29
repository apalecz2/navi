-- 0009_original_starts_at: which slot a moved occurrence belongs to.
--
-- update_item's scope=single retimes a row in place, and the materializer then
-- found the original time empty and filled it again, so a moved reminder fired
-- twice. This column remembers the time the schedule gave the row, and the
-- materializer matches on it.
--
-- NULL on every row that was never moved.

ALTER TABLE occurrences ADD COLUMN original_starts_at TEXT;
