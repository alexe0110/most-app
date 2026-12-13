-- +goose Up
-- Most Stickers (stickerbot) keeps its data in its own schema: each bot of the
-- series owns its data, so one bot's deploy or "delete my data" never touches
-- another's. The key shared across the series is the Telegram id; nothing here
-- references another bot's tables or functions. The packs themselves live in
-- Telegram and belong to the user; the bot keeps only what it needs to add to
-- them and to list them.
create schema stickers;

-- The bot's users. "Delete my data" hard-deletes the row; packs and settings go
-- with it, payments stay unlinked.
create table stickers.users (
    id         uuid        primary key default gen_random_uuid(),
    tg_user_id bigint      not null unique,
    lang       text        not null default 'ru',
    created_at timestamptz not null default now()
);

-- A sticker set the bot created for the user: a regular sticker pack or a
-- custom-emoji mosaic. A deleted pack keeps its row (deleted_at) because the free
-- mosaic limit counts mosaics made, not mosaics kept.
create table stickers.packs (
    id         uuid        primary key default gen_random_uuid(),
    user_id    uuid        not null references stickers.users (id) on delete cascade,
    kind       text        not null
        constraint packs_kind_check check (kind in ('stickers', 'mosaic')),
    name       text        not null unique,
    title      text        not null,
    count      integer     not null default 0,
    cols       integer     not null default 0,
    rows       integer     not null default 0,
    -- The sticker pack new stickers go to; mosaics are never current.
    current    boolean     not null default false,
    created_at timestamptz not null default now(),
    deleted_at timestamptz,
    constraint packs_current_check check (not current or (kind = 'stickers' and deleted_at is null))
);

-- At most one current pack per user.
create unique index packs_one_current on stickers.packs (user_id) where current;
create index packs_user_created_at on stickers.packs (user_id, created_at);

-- Per-user settings of the bot. A missing row means: no Pro, no pending title.
create table stickers.settings (
    user_id    uuid        primary key references stickers.users (id) on delete cascade,
    pro_until  timestamptz,
    -- Title for the next new sticker pack, set by /newpack; null means none.
    next_title text,
    updated_at timestamptz not null default now()
);

-- A Telegram Stars payment. It outlives the user (user_id set null) and keeps the
-- Telegram id: a refund needs both the charge id and the payer.
create table stickers.payments (
    id          uuid        primary key default gen_random_uuid(),
    user_id     uuid        references stickers.users (id) on delete set null,
    tg_user_id  bigint      not null,
    charge_id   text        not null unique,
    payload     text        not null,
    amount      integer     not null,
    created_at  timestamptz not null default now(),
    refunded_at timestamptz
);

-- +goose Down
drop schema stickers cascade;
