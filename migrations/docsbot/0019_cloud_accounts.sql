-- +goose Up
-- A connection names the provider account that granted it: an opaque keyed hash
-- of the provider's stable user id (platform/oauth), never the id itself or a
-- profile field. Null means unknown, as for every connection made before now.
-- generation grows with every new consent, so work started under an older grant
-- can tell it is stale.
alter table integrations
    add column account_key text,
    add column generation  bigint not null default 0;

update integrations set refresh_token_enc = null where bot = 'docs' and status = 'disconnected';

-- Old upload jobs carry no account or generation. Leave the Telegram files
-- available for an explicit transfer under the verified connection.
update documents set backup_status = 'none', backup_reason = null
where status = 'saved' and remote_id is null and backup_status in ('pending', 'uploading');

-- The account that holds a document's cloud copy. Null means unverified, as for
-- every copy made before now: a working token today proves nothing about them.
-- It means something only while remote_id is set. No check constraint ties the
-- two: an old binary clears remote_id alone (ClaimFailedForRetry) and must keep
-- working. Instead every new query that clears remote_id clears backup_account
-- too, and readers ignore backup_account without remote_id.
alter table documents
    add column backup_account text;

-- A cached folder belongs to the account it was found in. Null rows, all of them
-- so far, match no account.
alter table drive_folders
    add column account_key text;

-- +goose Down
-- The old schema cannot tell accounts apart: refuse to lose bindings rather than
-- let old code treat one account's copies as another's. Old binaries run on this
-- schema as it is, so rolling back the binary needs no downgrade.
-- +goose StatementBegin
do $$
begin
    if exists (select 1 from integrations where account_key is not null)
        or exists (select 1 from documents where backup_account is not null)
        or exists (select 1 from drive_folders where account_key is not null) then
        raise exception 'cloud account bindings exist, cannot roll back 0019';
    end if;
end
$$;
-- +goose StatementEnd
alter table drive_folders
    drop column account_key;
alter table documents
    drop column backup_account;
alter table integrations
    drop column generation;
alter table integrations
    drop column account_key;
