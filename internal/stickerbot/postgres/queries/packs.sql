-- name: GetCurrentPack :one
select *
from sticker_packs
where user_id = @user_id
  and current;

-- name: ListPacks :many
-- Newest first; deleted packs are hidden.
select *
from sticker_packs
where user_id = @user_id
  and deleted_at is null
order by created_at desc, id desc
limit @max_rows;

-- name: GetPack :one
select *
from sticker_packs
where user_id = @user_id
  and id = @id
  and deleted_at is null;

-- name: GetPackByName :one
select *
from sticker_packs
where user_id = @user_id
  and name = @name
  and deleted_at is null;

-- name: ClearCurrentPack :exec
update sticker_packs
set current = false
where user_id = @user_id
  and current;

-- name: InsertPack :one
insert into sticker_packs (user_id, kind, name, title, count, cols, rows, current)
values (@user_id, @kind, @name, @title, @count, @cols, @rows, @current)
returning *;

-- name: SetPackCount :exec
update sticker_packs
set count = @count
where user_id = @user_id
  and id = @id;

-- name: MakePackCurrent :execrows
-- Only a live sticker pack can be current; a mosaic or a deleted pack matches no row.
update sticker_packs
set current = true
where user_id = @user_id
  and id = @id
  and kind = 'stickers'
  and deleted_at is null;

-- name: SoftDeletePack :exec
update sticker_packs
set deleted_at = now(),
    current    = false
where user_id = @user_id
  and id = @id
  and deleted_at is null;

-- name: CountMosaicsSince :one
-- Deleted mosaics count too: the limit is on mosaics made.
select count(*)
from sticker_packs
where user_id = @user_id
  and kind = 'mosaic'
  and created_at >= @since;

-- name: DeleteUserPacks :exec
-- Hard delete, mosaics included: the user asked to delete their data.
delete from sticker_packs
where user_id = @user_id;
