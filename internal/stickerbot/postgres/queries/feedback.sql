-- name: InsertFeedbackMessages :exec
-- All messages of one request (the header and the copies) get one feedback_id.
with request as (select gen_random_uuid() as id)
insert
into stickers.feedback_messages (feedback_id, user_id, chat_id, chat_message_id)
select request.id, @user_id, @chat_id, m.chat_message_id
from request,
     unnest(@chat_message_ids::bigint[]) as m (chat_message_id);

-- name: DeleteExpiredFeedback :exec
-- The retention of support links, anyone's: the bot has no purge job, so it
-- runs with each new request, in its transaction.
delete
from stickers.feedback_messages
where created_at < @expired;

-- name: CountFeedbackSince :one
-- An album is one request, hence distinct feedback_id.
select count(distinct feedback_id)
from stickers.feedback_messages
where user_id = @user_id
  and created_at >= @since;

-- name: FeedbackAuthor :one
-- A deleted user has no row, and their links went with it.
select u.tg_user_id
from stickers.feedback_messages f
         join stickers.users u on u.id = f.user_id
where f.chat_id = @chat_id
  and f.chat_message_id = @chat_message_id;
