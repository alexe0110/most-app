-- name: GetSettings :one
select pro_until, next_title
from sticker_settings
where user_id = @user_id;

-- name: SetNextTitle :exec
-- A null title clears it; the other settings of an existing row stay.
insert into sticker_settings (user_id, next_title)
values (@user_id, sqlc.narg(next_title))
on conflict (user_id) do update
    set next_title = excluded.next_title,
        updated_at = now();

-- name: ExtendPro :one
-- Pro runs from now if it has lapsed, otherwise from its current end.
insert into sticker_settings (user_id, pro_until)
values (@user_id, now() + @period::interval)
on conflict (user_id) do update
    set pro_until  = greatest(coalesce(sticker_settings.pro_until, now()), now()) + @period::interval,
        updated_at = now()
returning pro_until::timestamptz;

-- name: ShortenPro :exec
update sticker_settings
set pro_until  = pro_until - @period::interval,
    updated_at = now()
where user_id = @user_id
  and pro_until is not null;

-- name: DeleteSettings :exec
delete from sticker_settings
where user_id = @user_id;
