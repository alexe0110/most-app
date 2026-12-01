-- name: UpsertIntegration :one
insert into integrations (user_id, bot, provider, refresh_token_enc, status)
values ($1, $2, $3, $4, $5)
on conflict (user_id, bot, provider) do update
    set refresh_token_enc = excluded.refresh_token_enc,
        status            = excluded.status,
        updated_at        = now()
returning *;

-- name: GetIntegration :one
select *
from integrations
where user_id = $1
  and bot = $2
  and provider = $3;

-- name: SetIntegrationStatus :exec
update integrations
set status     = $4,
    updated_at = now()
where user_id = $1
  and bot = $2
  and provider = $3;

-- name: ReplaceRefreshToken :exec
-- Store a rotated refresh token. The match on the old ciphertext keeps a
-- reconnect that landed during the refresh: its token is newer, so the
-- rotation becomes a no-op.
update integrations
set refresh_token_enc = @new_enc,
    updated_at        = now()
where user_id = @user_id
  and bot = @bot
  and provider = @provider
  and refresh_token_enc = @old_enc;

-- name: DeleteUserIntegrations :exec
delete
from integrations
where user_id = @user_id;
