-- +goose Up
-- The cloud the user picked for their documents; null means Telegram only. It is
-- the user's choice, kept apart from integrations: a revoked grant still names
-- the chosen cloud until the user reconnects or disconnects it.
alter table docs_settings
    add column storage_provider text
        constraint docs_settings_storage_provider_check
        check (storage_provider in ('google', 'yandex'));

-- Users connected so far chose Google Drive, revoked ones included. Upsert, so an
-- existing row keeps its other settings.
insert into docs_settings (user_id, storage_provider)
select user_id, provider
from integrations
where bot = 'docs'
  and provider = 'google'
  and status in ('active', 'revoked')
on conflict (user_id) do update
    set storage_provider = excluded.storage_provider;

-- +goose Down
-- Rows the backfill created stay with default settings, which is what a missing
-- row means anyway.
alter table docs_settings
    drop column storage_provider;
