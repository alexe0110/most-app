-- name: UpsertIntegration :one
-- Stores a new consent. Every consent is a new generation, even for the same
-- account; the account is the new grant's own, null when the provider did not
-- tell it.
insert into integrations (user_id, bot, provider, refresh_token_enc, status, account_key, generation)
values (@user_id, @bot, @provider, @refresh_token_enc, @status, sqlc.narg(account_key), 1)
on conflict (user_id, bot, provider) do update
    set refresh_token_enc = excluded.refresh_token_enc,
        status            = excluded.status,
        account_key       = excluded.account_key,
        generation        = integrations.generation + 1,
        updated_at        = now()
returning *;

-- name: GetIntegration :one
select i.*
from integrations i
join users u on u.id = i.user_id
where i.user_id = $1
  and i.bot = $2
  and i.provider = $3
  and u.deleted_at is null;

-- name: DisconnectIntegration :exec
-- The user turned the cloud off: its token is not kept for a disconnected
-- account. The account stays, to tell a returning account from another one.
update integrations
set status            = 'disconnected',
    refresh_token_enc = null,
    updated_at        = now()
where user_id = @user_id
  and bot = @bot
  and provider = @provider;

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
  and status = @status
  and refresh_token_enc = @old_enc;

-- name: DeleteUserIntegrations :exec
delete
from integrations
where user_id = @user_id;

-- name: RevokeMatchingIntegration :execrows
update integrations
set status = 'revoked', updated_at = now()
where user_id = @user_id and bot = @bot and provider = @provider
  and status = 'active' and refresh_token_enc = @refresh_token_enc;

-- name: LockIntegration :one
select *
from integrations
where user_id = @user_id and bot = @bot and provider = @provider
for no key update;

-- name: SetIntegrationAccountKey :exec
-- Fills the account of a grant connected before accounts were known. Only the
-- grant the lookup used, still active in the same generation, gets it.
update integrations
set account_key = @account_key::text
where user_id = @user_id and bot = @bot and provider = @provider
  and status = 'active' and account_key is null
  and generation = @generation and refresh_token_enc = @refresh_token_enc;
