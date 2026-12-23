-- name: LockUser :one
-- The first lock of every transaction that decides by the user's purchases and
-- mosaics; the order is users, settings, payments. "No key update" lets through
-- the key-share locks of inserts that reference the user.
select id
from stickers.users
where id = @id
for no key update;

-- name: CountMosaicUses :one
-- free_used: free mosaics of the window, unsettled and deleted ones too. A mosaic
-- pack without an attempt was made before attempts were recorded, or by the old
-- version during a deploy: what paid for it is unknown, so it counts as free.
-- pending: attempts whose outcome is not known yet, of any age.
select ((select count(*)
         from stickers.mosaic_uses m
         where m.user_id = @user_id
           and m.source = 'free'
           and m.status <> 'released'
           and m.created_at >= @since)
    + (select count(*)
       from stickers.packs p
       where p.user_id = @user_id
         and p.kind = 'mosaic'
         and p.created_at >= @since
         and not exists (select 1 from stickers.mosaic_uses m where m.pack_id = p.id)))::bigint as free_used,
       (select count(*)
        from stickers.mosaic_uses m
        where m.user_id = @user_id
          and m.status = 'reserved') as pending;

-- name: ListLots :many
-- The user's unrefunded purchases of mosaics with units left, oldest first. An
-- unsettled attempt holds its unit.
select p.charge_id, (p.units - count(m.id))::integer as units_left
from stickers.payments p
         left join stickers.mosaic_uses m on m.payment_id = p.id and m.status <> 'released'
where p.user_id = @user_id
  and p.units is not null
  and p.refunded_at is null
group by p.id
having p.units > count(m.id)
order by p.created_at, p.id;

-- name: InsertMosaicUse :exec
-- A charge id is given exactly for a paid mosaic.
insert into stickers.mosaic_uses (id, user_id, source, payment_id, set_name, title, cols, rows, created_at)
values (@id, @user_id, @source,
        (select p.id from stickers.payments p where p.charge_id = sqlc.narg(charge_id)::text),
        @set_name, @title, @cols, @rows, @created_at);

-- name: LockReservedUse :one
select id
from stickers.mosaic_uses
where id = @id
  and user_id = @user_id
  and status = 'reserved'
for update;

-- name: CommitMosaicUse :exec
-- In the transaction that locked the row and inserted the pack.
update stickers.mosaic_uses
set status     = 'committed',
    pack_id    = @pack_id,
    settled_at = now()
where id = @id;

-- name: ReleaseMosaicUse :execrows
-- A settled attempt matches no row.
update stickers.mosaic_uses
set status     = 'released',
    settled_at = now()
where id = @id
  and status = 'reserved';

-- name: ListStaleUses :many
-- Everyone's attempts nobody settled, oldest first, for the recovery pass: a
-- page of those that come after the given one.
select m.id, m.user_id, u.tg_user_id, m.set_name, m.cols, m.rows, m.created_at
from stickers.mosaic_uses m
         join stickers.users u on u.id = m.user_id
where m.status = 'reserved'
  and m.created_at < @before
  and (m.created_at, m.id) > (@after_at::timestamptz, @after_id::uuid)
order by m.created_at, m.id
limit @max_rows;

-- name: InsertEvent :exec
-- An empty user_id stores the event anonymously.
insert into stickers.events (user_id, name, props)
values (sqlc.narg(user_id), @name, @props);

-- name: DeleteEventsBefore :exec
-- Skips the rows a data deletion is removing right now, so the two never wait
-- for each other.
delete
from stickers.events
where id in (select e.id
             from stickers.events e
             where e.created_at < @before
             for update skip locked);
