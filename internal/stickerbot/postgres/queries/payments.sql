-- name: InsertPayment :one
-- A charge id seen before inserts nothing (no rows): Telegram may deliver the
-- same successful_payment twice.
insert into sticker_payments (user_id, tg_user_id, charge_id, payload, amount)
values (@user_id, @tg_user_id, @charge_id, @payload, @amount)
on conflict (charge_id) do nothing
returning id;

-- name: GetPayment :one
select *
from sticker_payments
where charge_id = @charge_id;

-- name: MarkPaymentRefunded :execrows
update sticker_payments
set refunded_at = now()
where charge_id = @charge_id
  and refunded_at is null;

-- name: UnlinkPayments :exec
-- The payment stays for refunds (charge id and payer), without the user.
update sticker_payments
set user_id = null
where user_id = @user_id;
