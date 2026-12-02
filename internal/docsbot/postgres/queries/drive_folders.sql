-- name: UpsertDriveFolder :one
insert into drive_folders (user_id, provider, category, drive_folder_id)
values (@user_id, @provider, @category, @drive_folder_id)
on conflict (user_id, provider, category) do update
    set drive_folder_id = excluded.drive_folder_id
returning *;

-- name: GetDriveFolder :one
select *
from drive_folders
where user_id = @user_id
  and provider = @provider
  and category = @category;

-- name: DeleteDriveFolder :exec
delete
from drive_folders
where user_id = @user_id
  and provider = @provider
  and category = @category;

-- name: DeleteUserDriveFolders :exec
delete
from drive_folders
where user_id = @user_id;

-- name: DeleteUserProviderFolders :exec
delete
from drive_folders
where user_id = @user_id
  and provider = @provider;
