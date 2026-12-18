-- name: InsertPayment :one
-- A charge id seen before inserts nothing (no rows): Telegram may deliver the
-- same successful_payment twice.
insert into stickers.payments (user_id, tg_user_id, charge_id, payload, amount, product, issue)
values (sqlc.narg(user_id), @tg_user_id, @charge_id, @payload, @amount, sqlc.narg(product), sqlc.narg(issue))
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
insert into stickers.payments (tg_user_id, charge_id, payload, amount, refunded_at)
values (@tg_user_id, @charge_id, '', 0, now())
on conflict (charge_id) do nothing
returning *;

-- name: MarkPaymentRefunded :one
update stickers.payments
set refunded_at = now()
where charge_id = @charge_id
  and refunded_at is null
returning *;
