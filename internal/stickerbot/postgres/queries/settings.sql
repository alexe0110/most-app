-- name: GetSettings :one
select pro_until, next_title
from stickers.settings
where user_id = @user_id;

-- name: SetNextTitle :exec
-- A null title clears it; the other settings of an existing row stay.
insert into stickers.settings (user_id, next_title)
values (@user_id, sqlc.narg(next_title))
on conflict (user_id) do update
    set next_title = excluded.next_title,
        updated_at = now();

-- name: GrantPro :one
-- Pro runs from at if it has lapsed, otherwise from its current end. The upsert
-- locks the user's settings row, so grants to one user apply one at a time.
-- sqlc.arg: "at" is a keyword, so @at does not parse.
insert into stickers.settings (user_id, pro_until)
values (@user_id, sqlc.arg(at)::timestamptz + @period::interval)
on conflict (user_id) do update
    set pro_until  = greatest(coalesce(settings.pro_until, sqlc.arg(at)::timestamptz), sqlc.arg(at)::timestamptz)
                     + @period::interval,
        updated_at = now()
returning pro_until::timestamptz;

-- name: LockSettings :one
-- Locks the user's settings row; a refund takes it after the user's row and
-- before the payment rows.
select pro_until
from stickers.settings
where user_id = @user_id
for update;

-- name: ShortenPro :one
update stickers.settings
set pro_until  = pro_until - @shift::interval,
    updated_at = now()
where user_id = @user_id
  and pro_until is not null
returning pro_until::timestamptz;
