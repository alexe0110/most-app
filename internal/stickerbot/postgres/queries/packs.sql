-- name: GetCurrentPack :one
select *
from stickers.packs
where user_id = @user_id
  and current;

-- name: ListPacksOfKind :many
-- Newest first; the current pack is shown apart (GetCurrentPack), deleted ones are hidden.
select *
from stickers.packs
where user_id = @user_id
  and kind = @kind
  and not current
  and deleted_at is null
order by created_at desc, id desc
limit @max_rows offset @skip_rows;

-- name: CountPacksOfKind :one
-- The rows ListPacksOfKind pages through.
select count(*)
from stickers.packs
where user_id = @user_id
  and kind = @kind
  and not current
  and deleted_at is null;

-- name: GetPack :one
select *
from stickers.packs
where user_id = @user_id
  and id = @id
  and deleted_at is null;

-- name: GetPackByName :one
select *
from stickers.packs
where user_id = @user_id
  and name = @name
  and deleted_at is null;

-- name: ClearCurrentPack :exec
update stickers.packs
set current = false
where user_id = @user_id
  and current;

-- name: InsertPack :one
insert into stickers.packs (user_id, kind, name, title, count, cols, rows, current)
values (@user_id, @kind, @name, @title, @count, @cols, @rows, @current)
returning *;

-- name: SetPackCount :exec
update stickers.packs
set count = @count
where user_id = @user_id
  and id = @id;

-- name: SetPackTitle :execrows
-- A deleted pack or another user's matches no row.
update stickers.packs
set title = @title
where user_id = @user_id
  and id = @id
  and deleted_at is null;

-- name: ListOtherStickerTitles :many
-- Deleted packs too: a continuation keeps its number after its predecessor is gone.
select distinct title
from stickers.packs
where user_id = @user_id
  and kind = 'stickers'
  and id <> @id;

-- name: MakePackCurrent :execrows
-- Only a live sticker pack can be current; a mosaic or a deleted pack matches no row.
update stickers.packs
set current = true
where user_id = @user_id
  and id = @id
  and kind = 'stickers'
  and deleted_at is null;

-- name: SoftDeletePack :exec
update stickers.packs
set deleted_at = now(),
    current    = false
where user_id = @user_id
  and id = @id
  and deleted_at is null;

-- name: CountMosaicsSince :one
-- Deleted mosaics count too: the limit is on mosaics made.
select count(*)
from stickers.packs
where user_id = @user_id
  and kind = 'mosaic'
  and created_at >= @since;
