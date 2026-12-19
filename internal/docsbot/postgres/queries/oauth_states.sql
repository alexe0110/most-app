-- name: CreateOAuthState :exec
-- A versioned verifier rejects pre-deployment states that may have survived deletion.
insert into oauth_states (state, user_id, bot, provider, verifier, expires_at, created_at)
values (@state, @user_id, @bot, @provider, 'v3:' || @verifier::text, @expires_at, clock_timestamp());

-- name: ClaimOAuthState :one
-- Keep the cancellation digest stable while replacing PKCE with a private claim.
with candidate as (
    select o.state, o.user_id, o.bot, o.provider, o.verifier, o.expires_at
    from oauth_states o
    where o.state = @state and o.bot = @bot and o.provider = @provider
      and o.verifier like 'v3:%' and o.expires_at > clock_timestamp()
    for update
)
update oauth_states s
set verifier = 'claimed:' || @claim::text
from candidate c
where s.state = c.state
returning c.user_id, c.bot, c.provider, substring(c.verifier from 4)::text as verifier, c.expires_at;

-- name: ConsumeOAuthClaim :one
delete from oauth_states
where state = @state and user_id = @user_id and bot = @bot and provider = @provider
  and verifier = 'claimed:' || @claim::text and expires_at > clock_timestamp()
returning created_at;

-- name: DeleteOAuthClaim :exec
delete from oauth_states
where state = @state and verifier = 'claimed:' || @claim::text;

-- name: CancelOAuthState :exec
delete from oauth_states
where state = @state and user_id = @user_id and bot = @bot and provider = @provider
  and (verifier like 'v3:%' or verifier like 'claimed:%');

-- name: DeleteUserOAuthStates :exec
delete from oauth_states where user_id = $1;

-- name: DeleteProviderOAuthStates :exec
delete from oauth_states
where user_id = @user_id and bot = @bot and provider = @provider;

-- name: DeleteOlderProviderOAuthStates :exec
-- A delayed exchange must not replace a newer successful consent.
delete from oauth_states
where user_id = @user_id and bot = @bot and provider = @provider
  and created_at <= @created_at;
