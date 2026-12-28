-- name: UpsertDriveFolder :one
-- One cached folder per category and cloud: the account that found it last
-- holds the row.
insert into drive_folders (user_id, provider, category, drive_folder_id, account_key)
values (@user_id, @provider, @category, @drive_folder_id, @account_key::text)
on conflict (user_id, provider, category) do update
    set drive_folder_id = excluded.drive_folder_id,
        account_key     = excluded.account_key
returning *;

-- name: GetDriveFolder :one
-- Only the account's own folder; a row of another account, or of an unknown
-- one (null), is not found.
select *
from drive_folders
where user_id = @user_id
  and provider = @provider
  and category = @category
  and account_key = @account_key::text;

-- name: DeleteDriveFolder :exec
delete
from drive_folders
where user_id = @user_id
  and provider = @provider
  and category = @category
  and account_key = @account_key::text;

-- name: DeleteUserDriveFolders :exec
delete
from drive_folders
where user_id = @user_id;

-- name: DriveFolderReservationAge :one
-- Seconds since a folder creation was last reserved in the account, by any of
-- its users. The database clock on both sides: it also wrote created_at.
select extract(epoch from now() - created_at)::double precision as seconds
from drive_folders
where provider = 'google' and account_key = @account_key::text and category = @category
order by created_at desc
limit 1;

-- name: ClearDriveFolderReservation :exec
delete from drive_folders
where provider = 'google' and account_key = @account_key::text and category = @category;
