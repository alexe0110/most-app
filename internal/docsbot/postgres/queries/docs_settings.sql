-- name: GetInlineEnabled :one
-- A missing row means the default: enabled.
select coalesce(
    (select inline_enabled from docs_settings where user_id = @user_id),
    true
)::boolean as inline_enabled;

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

-- name: SetStorageProvider :exec
-- Records the cloud the user connected; other settings of an existing row stay.
insert into docs_settings (user_id, storage_provider)
values (@user_id, @storage_provider)
on conflict (user_id) do update
    set storage_provider = excluded.storage_provider,
        updated_at       = now();

-- name: ClearStorageProvider :exec
-- Only the cloud being disconnected is cleared: if the user already chose another
-- one, that choice stays.
update docs_settings
set storage_provider = null,
    updated_at       = now()
where user_id = @user_id
  and storage_provider = @storage_provider;

-- name: DeleteUserDocsSettings :exec
delete from docs_settings
where user_id = @user_id;
