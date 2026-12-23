-- name: EnsureUser :one
-- A returning user keeps their id and stored lang; the no-op update (not do
-- nothing) is what makes returning give the existing id.
insert into stickers.users (tg_user_id, lang)
values ($1, $2)
on conflict (tg_user_id) do update
    set tg_user_id = excluded.tg_user_id
returning id;

-- name: GetUserByTgID :one
select id
from stickers.users
where tg_user_id = $1;

-- name: DeleteUser :exec
-- Packs, settings, mosaic attempts, events and support links go with the user (on
-- delete cascade); payments stay for refunds, unlinked (on delete set null).
delete from stickers.users
where id = @id;
