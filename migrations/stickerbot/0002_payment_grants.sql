-- +goose Up
-- The payments table becomes the ledger Pro is derived from. Each charge keeps
-- the offer it settled for and the period it granted, so a refund takes off only
-- the unused rest of that period. Rows recorded before this migration keep null
-- columns: their period was never recorded, and guessing it could take time
-- from another purchase.
alter table stickers.payments
    -- Amounts are stored as charged, whatever Telegram reports.
    alter column amount type bigint,
    -- Offer (product and its version) the charge settled for; null for rows
    -- recorded before offers were stored, refund markers and charges that
    -- match no offer.
    add column product      text,
    -- The Pro period this charge granted; null when it granted none. A refund
    -- cuts period_end; a refund of an earlier grant moves both back.
    add column period_start timestamptz,
    add column period_end   timestamptz,
    -- Why a settled charge granted nothing and waits for support; null if none.
    -- Refunding the charge closes the case.
    add column issue        text
        constraint payments_issue_check
        check (issue in ('unknown_offer', 'payer_mismatch', 'no_profile')),
    add constraint payments_period_check
        check ((period_start is null) = (period_end is null) and period_start <= period_end);

-- A refund moves the payer's later grants; deleting a user unlinks their
-- payments. Both look payments up by user.
create index payments_user_id_idx on stickers.payments (user_id) where user_id is not null;

-- +goose Down
drop index stickers.payments_user_id_idx;
alter table stickers.payments
    drop constraint payments_period_check,
    drop column issue,
    drop column period_end,
    drop column period_start,
    drop column product,
    alter column amount type integer;
