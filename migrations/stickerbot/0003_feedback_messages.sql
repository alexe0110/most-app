-- +goose Up
-- Links a message in the support chat (FEEDBACK_CHAT_ID) to the user who wrote
-- the request, so a staff reply to it reaches the right user. Only the link is
-- stored: the text and files stay in Telegram. Most Stickers keeps its own
-- table, like the rest of its data: a reply resolves only this bot's requests.
-- user_id cascades: "delete my data" hard-deletes the user, the links go with
-- them, and a later staff reply finds nobody instead of recreating the profile.
-- chat_id is part of the key because message ids are unique only within a chat:
-- changing FEEDBACK_CHAT_ID must not make an old id point at the wrong user.
-- feedback_id groups the header and the copies of one request, so an album is
-- counted as one request by the hourly limit.
create table stickers.feedback_messages (
    id              uuid        primary key default gen_random_uuid(),
    feedback_id     uuid        not null,
    user_id         uuid        not null references stickers.users (id) on delete cascade,
    chat_id         bigint      not null,
    chat_message_id bigint      not null,
    created_at      timestamptz not null default now(),
    unique (chat_id, chat_message_id)
);

create index feedback_messages_user_created_at on stickers.feedback_messages (user_id, created_at);
-- The bot has no purge job: each new request deletes the links past their
-- retention by age alone.
create index feedback_messages_created_at on stickers.feedback_messages (created_at);

-- +goose Down
drop table stickers.feedback_messages;
