-- +goose Up
-- The version running meanwhile may be deleting a user's data, which locks users
-- and then payments. The statements below take the two the other way round and
-- would deadlock with it, so both are locked here in its order, each in the
-- strongest mode a statement needs: a new foreign key, a change of the table.
lock table stickers.users in share row exclusive mode;
lock table stickers.payments in access exclusive mode;

-- How many mosaics a charge bought; null for a Pro period, for charges recorded
-- before mosaics were sold and for charges that bought nothing. The payment row
-- is the purchase itself and never changes; what is left of it is counted from
-- mosaic_uses.
alter table stickers.payments
    add column units integer
        constraint payments_units_check check (units > 0),
    add constraint payments_units_or_period_check
        check (units is null or period_start is null);

-- One attempt to make a mosaic and what it is paid with. The row is written
-- before Telegram is asked for the set, so a crash or a lost answer leaves the
-- set's name to settle the attempt by.
create table stickers.mosaic_uses (
    -- Made by the bot before the insert, so an attempt whose insert lost its
    -- answer can still be released.
    id         uuid        primary key,
    user_id    uuid        not null references stickers.users (id) on delete cascade,
    -- What pays for the mosaic, decided when the row is written: active Pro, a
    -- free mosaic of the window or a unit of a purchase.
    source     text        not null
        constraint mosaic_uses_source_check check (source in ('pro', 'free', 'paid')),
    payment_id uuid        references stickers.payments (id),
    -- reserved: the outcome is not known yet; committed: the pack is stored;
    -- released: there is no set and nothing was spent.
    status     text        not null default 'reserved'
        constraint mosaic_uses_status_check check (status in ('reserved', 'committed', 'released')),
    set_name   text        not null unique,
    title      text        not null,
    cols       integer     not null,
    rows       integer     not null,
    -- One pack per attempt; a deleted pack keeps its row and still counts.
    pack_id    uuid        unique references stickers.packs (id) on delete cascade,
    -- Set by the bot: the free window is counted on its clock.
    created_at timestamptz not null,
    settled_at timestamptz,
    constraint mosaic_uses_payment_check check ((source = 'paid') = (payment_id is not null)),
    constraint mosaic_uses_pack_check check ((status = 'committed') = (pack_id is not null)),
    constraint mosaic_uses_settled_check check ((status = 'reserved') = (settled_at is null))
);

-- The user's window.
create index mosaic_uses_user_created_at on stickers.mosaic_uses (user_id, created_at);
-- What is left of a purchase.
create index mosaic_uses_payment on stickers.mosaic_uses (payment_id) where payment_id is not null;
-- Attempts whose outcome is still unknown, oldest first.
create index mosaic_uses_reserved on stickers.mosaic_uses (created_at) where status = 'reserved';

-- Product events, in the form every bot of the series keeps them (docs/metrics.md).
create table stickers.events (
    id         uuid        primary key default gen_random_uuid(),
    user_id    uuid        references stickers.users (id) on delete cascade,
    name       text        not null,
    props      jsonb       not null default '{}',
    created_at timestamptz not null default now()
);

create index events_name_created_at on stickers.events (name, created_at);
create index events_user_created_at on stickers.events (user_id, created_at);
-- The purge goes by age alone.
create index events_created_at on stickers.events (created_at);

-- +goose Down
-- As in Up: the first lock keeps data deletions out. It lets through the inserts
-- into payments and packs, which check their user last: they end before the
-- drops, whose foreign keys lock users exclusively. The version that uses the
-- tables below must be stopped.
lock table stickers.users in share row exclusive mode;
lock table stickers.payments, stickers.packs in access exclusive mode;
drop table stickers.events;
drop table stickers.mosaic_uses;
alter table stickers.payments
    drop constraint payments_units_or_period_check,
    drop column units;
