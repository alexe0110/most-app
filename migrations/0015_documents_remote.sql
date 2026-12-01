-- +goose Up
-- A document may live in another cloud than Google Drive, so the file id gets a
-- neutral name and the row records which cloud holds it. Every file uploaded so
-- far went to Google Drive.
alter table documents
    rename column drive_file_id to remote_id;
alter table documents
    add column backup_provider text
        constraint documents_backup_provider_check
        check (backup_provider in ('google', 'yandex'));
update documents
set backup_provider = 'google'
where remote_id is not null;
-- A file id means nothing without its cloud, and a cloud without a file is no copy.
alter table documents
    add constraint documents_remote_provider_check
        check ((remote_id is null) = (backup_provider is null));

-- +goose Down
-- The old schema cannot tell a Yandex file from a Google one: refuse to lose that
-- rather than let the old code treat a Yandex id as a Drive file.
-- +goose StatementBegin
do $$
begin
    if exists (select 1 from documents where backup_provider = 'yandex') then
        raise exception 'documents backed up to yandex exist, cannot roll back 0015';
    end if;
end
$$;
-- +goose StatementEnd
alter table documents
    drop constraint documents_remote_provider_check;
alter table documents
    drop column backup_provider;
alter table documents
    rename column remote_id to drive_file_id;
