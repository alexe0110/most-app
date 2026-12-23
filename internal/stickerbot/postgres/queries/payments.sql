-- name: InsertPayment :one
-- A charge id seen before inserts nothing (no rows): Telegram may deliver the
-- same successful_payment twice.
insert into stickers.payments (user_id, tg_user_id, charge_id, payload, amount, product, units, issue)
values (sqlc.narg(user_id), @tg_user_id, @charge_id, @payload, @amount, sqlc.narg(product), sqlc.narg(units), sqlc.narg(issue))
on conflict (charge_id) do nothing
returning id;

-- name: SetPaymentGrant :exec
-- The Pro period a charge just inserted granted, in the same transaction.
update stickers.payments
set period_start = @period_start,
    period_end   = @period_end
where charge_id = @charge_id;

-- name: GetPayment :one
select *
from stickers.payments
where charge_id = @charge_id;

-- name: GetPayments :many
select *
from stickers.payments
where charge_id = any(@charge_ids::text[]);

-- name: InsertRefundMarker :one
-- A confirmed refund may arrive before the successful_payment update.
-- sqlc.arg: "at" is a keyword, so @at does not parse.
insert into stickers.payments (tg_user_id, charge_id, payload, amount, refunded_at)
values (@tg_user_id, @charge_id, '', 0, sqlc.arg(at))
on conflict (charge_id) do nothing
returning *;

-- name: GetPaymentForUpdate :one
select *
from stickers.payments
where charge_id = @charge_id
for update;

-- name: MarkPaymentRefunded :one
-- A null period_end keeps the stored one: a charge without a grant has none.
update stickers.payments
set refunded_at = sqlc.arg(at),
    period_end  = coalesce(sqlc.narg(period_end)::timestamptz, period_end)
where charge_id = @charge_id
  and refunded_at is null
returning *;

-- name: ShiftGrants :exec
-- Moves back the user's live grants stacked after a refunded one: those that
-- start at or after its original end.
update stickers.payments
set period_start = period_start - @shift::interval,
    period_end   = period_end - @shift::interval
where user_id = @user_id
  and refunded_at is null
  and charge_id <> @charge_id
  and period_start >= @stacked_from;

-- name: CountOpenPaymentCases :one
select count(*)
from stickers.payments
where issue is not null
  and refunded_at is null;

-- name: HasOpenPaymentCase :one
-- By tg_user_id: a payer without a profile has a case with no user_id. It tells
-- only that there is one, nothing about the payment.
select exists(select
              from stickers.payments
              where tg_user_id = @tg_user_id
                and issue is not null
                and refunded_at is null);

-- name: ListUserPayments :many
-- The user's own charges for payment support, newest first, with the mosaics
-- each paid for, made and still unsettled. By user_id, never by tg_user_id: the
-- payments of a deleted profile stay unlinked and must not show to the profile
-- the same Telegram account makes later.
select sqlc.embed(p),
       (select count(*)
        from stickers.mosaic_uses m
        where m.payment_id = p.id
          and m.status = 'committed') as used,
       (select count(*)
        from stickers.mosaic_uses m
        where m.payment_id = p.id
          and m.status = 'reserved') as pending
from stickers.payments p
where p.user_id = @user_id
order by p.created_at desc, p.charge_id
limit @max_rows;

-- name: GetUserPayment :one
-- One of the user's own charges, by user_id for the same reason.
select sqlc.embed(p),
       (select count(*)
        from stickers.mosaic_uses m
        where m.payment_id = p.id
          and m.status = 'committed') as used,
       (select count(*)
        from stickers.mosaic_uses m
        where m.payment_id = p.id
          and m.status = 'reserved') as pending
from stickers.payments p
where p.user_id = @user_id
  and p.charge_id = @charge_id;

-- name: CountPaymentUses :one
-- The mosaics a charge paid for, made and still unsettled: a refund leaves both.
select count(*) filter (where status = 'committed') as used,
       count(*) filter (where status = 'reserved')  as pending
from stickers.mosaic_uses
where payment_id = @payment_id;
