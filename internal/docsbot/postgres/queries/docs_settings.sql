-- name: GetInlineEnabled :one
-- Inline mode is off until the user turns it on: a missing row means off. The
-- column default (true) predates that, so every insert sets inline_enabled.
select coalesce(
    (select inline_enabled from docs_settings where user_id = @user_id),
    false
)::boolean as inline_enabled;

-- name: InsertInlineOffIfMissing :exec
-- A first /start writes inline mode off explicitly when the user has no row,
-- so a rollback to code that reads a missing row as on keeps the profile
-- opt-in. An existing row, an opt-in above all, is left as it is.
insert into docs_settings (user_id, inline_enabled)
values (@user_id, false)
on conflict (user_id) do nothing;

-- name: SetInlineEnabled :exec
insert into docs_settings (user_id, inline_enabled)
values (@user_id, @inline_enabled)
on conflict (user_id) do update
    set inline_enabled = excluded.inline_enabled,
        updated_at     = now();

-- name: GetStorageProvider :one
-- The cloud the user chose; a missing row or null means none.
select coalesce(
    (select storage_provider from docs_settings where user_id = @user_id),
    ''
)::text as storage_provider;

-- name: GetCloudBinding :one
-- The chosen cloud with its connection. No chosen cloud, or no live user, is no
-- row; a chosen cloud without an integration row is inactive at generation 0.
select s.storage_provider::text                 as provider,
       coalesce(i.status = 'active', false)::boolean as active,
       i.account_key,
       coalesce(i.generation, 0)::bigint        as generation
from docs_settings s
         join users u on u.id = s.user_id and u.deleted_at is null
         left join integrations i
                   on i.user_id = s.user_id and i.bot = 'docs' and i.provider = s.storage_provider
where s.user_id = @user_id
  and s.storage_provider is not null;

-- name: SetStorageProvider :exec
-- Records the cloud the user connected; other settings of an existing row stay.
-- Another chosen cloud is kept while its integration is active: one cloud at a
-- time; OAuth finalization refuses the newcomer. A revoked or disconnected one
-- gives way. A new row starts with inline mode off; an existing one keeps it.
insert into docs_settings as s (user_id, storage_provider, inline_enabled)
values (@user_id, @storage_provider, false)
on conflict (user_id) do update
    set storage_provider = excluded.storage_provider,
        updated_at       = now()
    where s.storage_provider is null
       or s.storage_provider = excluded.storage_provider
       or not exists (select 1
                      from integrations i
                      where i.user_id = s.user_id
                        and i.bot = 'docs'
                        and i.provider = s.storage_provider
                        and i.status = 'active');

-- name: ClearStorageProvider :exec
-- Only the cloud being disconnected is cleared: if the user already chose another
-- one, that choice stays.
update docs_settings
set storage_provider = null,
    updated_at       = now()
where user_id = @user_id
  and storage_provider = @storage_provider;

-- name: LastReconnectPrompt :one
select reconnect_prompt_at from docs_settings where user_id = @user_id;

-- name: MarkReconnectPrompt :exec
-- A chosen cloud already has settings. Never re-create them after deletion.
update docs_settings
set reconnect_prompt_at = now()
where user_id = @user_id;

-- name: DeleteUserDocsSettings :exec
delete from docs_settings
where user_id = @user_id;
