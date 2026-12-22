-- +goose Up
-- Inline mode becomes opt-in: from now on a missing docs_settings row reads as
-- off, and every writer sets inline_enabled explicitly (the column default true
-- stays; changing it would be DDL for no reader). Until now a user without a row
-- had inline mode on, so they get a row saying so: the upgrade changes nothing
-- they can see. It records today's effective setting, not a consent: whether
-- they ever wanted it cannot be told. Existing rows, opt-outs included, are left
-- as they are. users is shared by all bots, so a Most Stickers-only user gets a
-- row too; it only matters once they start Most Files, with the same behaviour
-- as before. Soft-deleted users get nothing.
insert into docs_settings (user_id, inline_enabled)
select id, true
from users
where deleted_at is null
on conflict (user_id) do nothing;

-- +goose Down
-- Nothing to undo. The rows cannot be told from ones users wrote, and the old
-- code reads a missing row as on, the same as these rows. Applying Up again
-- skips every user that has a row. A rollback of the code alone keeps new
-- profiles opt-in only where a row exists: the new code writes inline off on
-- the first /start. Without a row the old code shows inline mode on: profiles
-- that never sent /start (a file sent straight away), and users created
-- between this migration and the new code's start (off under the new code).
select 1;
