package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/alexe0110/most-app/internal/stickerbot"
)

// Feedback stores the links between support-chat messages and users in
// stickers.feedback_messages; it implements stickerbot.Feedback.
type Feedback struct {
	pool *pgxpool.Pool
	q    *Queries
}

var _ stickerbot.Feedback = (*Feedback)(nil)

// NewFeedback wires Feedback around an existing pool.
func NewFeedback(pool *pgxpool.Pool) *Feedback { return &Feedback{pool: pool, q: New(pool)} }

// RecordFeedback stores all messages of the request with one statement and
// deletes the expired links, in one transaction.
func (r *Feedback) RecordFeedback(ctx context.Context, rec stickerbot.FeedbackRecord, expired time.Time) error {
	uid, err := parseUUID(string(rec.User))
	if err != nil {
		return err
	}
	ids := make([]int64, len(rec.MessageIDs))
	for i, id := range rec.MessageIDs {
		ids[i] = int64(id)
	}
	return inTx(ctx, r.pool, func(q *Queries) error {
		if err := q.DeleteExpiredFeedback(ctx, ts(expired)); err != nil {
			return fmt.Errorf("delete expired feedback: %w", err)
		}
		err := q.InsertFeedbackMessages(ctx, InsertFeedbackMessagesParams{UserID: uid, ChatID: rec.ChatID, ChatMessageIds: ids})
		if err != nil {
			return fmt.Errorf("insert feedback messages: %w", err)
		}
		return nil
	})
}

// CountFeedbackSince counts the user's requests since the given time.
func (r *Feedback) CountFeedbackSince(ctx context.Context, user stickerbot.UserID, since time.Time) (int, error) {
	uid, err := parseUUID(string(user))
	if err != nil {
		return 0, err
	}
	n, err := r.q.CountFeedbackSince(ctx, CountFeedbackSinceParams{UserID: uid, Since: ts(since)})
	if err != nil {
		return 0, fmt.Errorf("count feedback: %w", err)
	}
	return int(n), nil
}

// FeedbackAuthor returns the Telegram id of the user behind a support-chat message.
func (r *Feedback) FeedbackAuthor(ctx context.Context, chatID int64, msgID int) (int64, error) {
	tgUser, err := r.q.FeedbackAuthor(ctx, FeedbackAuthorParams{ChatID: chatID, ChatMessageID: int64(msgID)})
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, stickerbot.ErrFeedbackNotFound
	}
	if err != nil {
		return 0, fmt.Errorf("feedback author: %w", err)
	}
	return tgUser, nil
}
