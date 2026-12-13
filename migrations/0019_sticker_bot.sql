-- +goose Up
-- Tables of Most Stickers (stickerbot). The packs themselves live in Telegram and
-- belong to the user; the bot keeps only what it needs to add to them and to list
-- them. Deleting data is per bot: "delete my data" in Most Files soft-deletes the
-- shared user, and ON DELETE RESTRICT keeps the purge from taking the packs and Pro
-- with it (the purge skips such a user).

-- A sticker set the bot created for the user: a regular sticker pack or a
-- custom-emoji mosaic. A deleted pack keeps its row (deleted_at) because the free
-- mosaic limit counts mosaics made, not mosaics kept.
create table sticker_packs (
    id         uuid        primary key default uuid_generate_v7(),
    user_id    uuid        not null references users (id) on delete restrict,
    kind       text        not null
        constraint sticker_packs_kind_check check (kind in ('stickers', 'mosaic')),
    name       text        not null unique,
    title      text        not null,
    count      integer     not null default 0,
    cols       integer     not null default 0,
    rows       integer     not null default 0,
    -- The sticker pack new stickers go to; mosaics are never current.
    current    boolean     not null default false,
    created_at timestamptz not null default now(),
    deleted_at timestamptz,
    constraint sticker_packs_current_check check (not current or (kind = 'stickers' and deleted_at is null))
);

-- At most one current pack per user.
create unique index sticker_packs_one_current on sticker_packs (user_id) where current;
create index sticker_packs_user_created_at on sticker_packs (user_id, created_at);

-- Per-user settings of the bot. A missing row means: no Pro, no pending title.
create table sticker_settings (
    user_id    uuid        primary key references users (id) on delete restrict,
    pro_until  timestamptz,
    -- Title for the next new sticker pack, set by /newpack; null means none.
    next_title text,
    updated_at timestamptz not null default now()
);

-- A Telegram Stars payment. It outlives the user (user_id set null) and keeps the
-- Telegram id: a refund needs both the charge id and the payer.
create table sticker_payments (
    id          uuid        primary key default uuid_generate_v7(),
    user_id     uuid        references users (id) on delete set null,
    tg_user_id  bigint      not null,
    charge_id   text        not null unique,
    payload     text        not null,
    amount      integer     not null,
    created_at  timestamptz not null default now(),
    refunded_at timestamptz
);

-- +goose Down
drop table sticker_payments;
drop table sticker_settings;
drop table sticker_packs;
