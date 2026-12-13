-- +goose Up
-- Folder ids are per cloud: the same category has one folder on Google Drive and
-- another on Yandex Disk. Every cached folder so far is a Google Drive one.
alter table drive_folders
    add column provider text not null default 'google';
alter table drive_folders
    drop constraint drive_folders_pkey,
    add primary key (user_id, provider, category);

-- +goose Down
-- The old key holds one folder per category, so only the Google ones can stay.
delete
from drive_folders
where provider <> 'google';
alter table drive_folders
    drop constraint drive_folders_pkey,
    add primary key (user_id, category);
alter table drive_folders
    drop column provider;
