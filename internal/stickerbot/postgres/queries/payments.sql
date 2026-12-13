-- name: InsertPayment :one
-- A charge id seen before inserts nothing (no rows): Telegram may deliver the
-- same successful_payment twice.
insert into stickers.payments (user_id, tg_user_id, charge_id, payload, amount)
values (@user_id, @tg_user_id, @charge_id, @payload, @amount)
on conflict (charge_id) do nothing
returning id;

-- name: GetPayment :one
select *
from stickers.payments
where charge_id = @charge_id;

-- name: MarkPaymentRefunded :execrows
update stickers.payments
set refunded_at = now()
where charge_id = @charge_id
  and refunded_at is null;
