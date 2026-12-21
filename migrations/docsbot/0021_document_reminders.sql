-- +goose Up
-- One expiry reminder per document: the calendar date the user typed, how many
-- days ahead to remind, and the instant computed from both in the bot's zone.
-- version is the reminder's identity for its scheduled job: every write takes
-- a new value from the sequence, so a job of an edited, or deleted and set
-- again, reminder finds another version and does nothing. sent_at closes the
-- reminder (sent, unreachable chat or a lapsed expiry). The reminder lives as
-- long as its document; user_id repeats the document's owner so that every
-- query scopes by user.
create sequence document_reminders_version_seq;

create table document_reminders (
    document_id uuid        primary key references documents (id) on delete cascade,
    user_id     uuid        not null references users (id) on delete cascade,
    expires_on  date        not null,
    lead_days   int         not null check (lead_days in (0, 1, 7, 30)),
    remind_at   timestamptz not null,
    version     bigint      not null default nextval('document_reminders_version_seq'),
    sent_at     timestamptz,
    created_at  timestamptz not null default now(),
    updated_at  timestamptz not null default now()
);

-- The user's upcoming expiries, soonest first.
create index document_reminders_user_expires_on on document_reminders (user_id, expires_on);

-- +goose Down
-- Scheduled expiry_reminder jobs go too: the sequence restarts after down and
-- up, so a leftover job's (user, document, version) could match a new
-- reminder and fire at the wrong time, or its unique key could swallow a new
-- job's insert. An old binary has no consumer for them anyway.
delete from river_job where kind = 'expiry_reminder';
drop table document_reminders;
drop sequence document_reminders_version_seq;
