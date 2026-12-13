-- name: EnsureUser :one
-- The same upsert as docsbot's (users is shared by the series; bots cannot import
-- each other, so each adapter carries its copy). A returning user, even a
-- soft-deleted one, is revived; the stored lang is kept. Soft deletion comes from
-- "delete my data" in another bot, which deleted that bot's data only.
insert into users (tg_user_id, lang)
values ($1, $2)
on conflict (tg_user_id) do update
    set deleted_at = null
returning id;

-- name: GetUserByTgID :one
select id
from users
where tg_user_id = $1
  and deleted_at is null;
