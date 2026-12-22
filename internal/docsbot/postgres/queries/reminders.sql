-- name: UpsertReminder :one
-- Sets the document's reminder, scoped by its owner: another user's or a
-- missing document yields no row. Every write takes a new version and reopens
-- the reminder (sent_at null), so the job of the previous version does nothing.
insert into document_reminders (document_id, user_id, expires_on, lead_days, remind_at)
select d.id, d.user_id, @expires_on::date, @lead_days::int, @remind_at::timestamptz
from documents d
where d.id = @document_id
  and d.user_id = @user_id
on conflict (document_id) do update
    set expires_on = excluded.expires_on,
        lead_days  = excluded.lead_days,
        remind_at  = excluded.remind_at,
        version    = nextval('document_reminders_version_seq'),
        sent_at    = null,
        updated_at = now()
returning *;

-- name: GetReminder :one
select *
from document_reminders
where document_id = @document_id
  and user_id = @user_id;

-- name: DeleteReminder :exec
delete
from document_reminders
where document_id = @document_id
  and user_id = @user_id;

-- name: ListUpcomingReminders :many
-- The user's reminders expiring on or after from_date, soonest first, with
-- their documents' titles; the document id orders equal dates.
select r.document_id, r.expires_on, r.lead_days, r.remind_at, r.version, r.sent_at, d.title
from document_reminders r
         join documents d on d.id = r.document_id and d.user_id = r.user_id
where r.user_id = @user_id
  and r.expires_on >= @from_date
order by r.expires_on, r.document_id
limit @max_rows;

-- name: CountUpcomingReminders :one
select count(*)
from document_reminders
where user_id = @user_id
  and expires_on >= @from_date;

-- name: GetDueReminder :one
-- The reminder a job was scheduled for, only while it is still that version,
-- not closed, and its document and owner are live: a soft-deleted user keeps
-- no reminders.
select r.*
from document_reminders r
         join documents d on d.id = r.document_id and d.user_id = r.user_id
         join users u on u.id = r.user_id and u.deleted_at is null
where r.document_id = @document_id
  and r.user_id = @user_id
  and r.version = @version
  and r.sent_at is null;

-- name: MarkReminderSent :execrows
-- Closes the reminder of that version only: an edit made meanwhile has another
-- version and stays open.
update document_reminders
set sent_at    = @sent_at,
    updated_at = now()
where document_id = @document_id
  and user_id = @user_id
  and version = @version
  and sent_at is null;

-- name: DeleteUserReminders :exec
delete
from document_reminders
where user_id = @user_id;
