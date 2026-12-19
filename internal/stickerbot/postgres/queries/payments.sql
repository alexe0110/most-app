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
