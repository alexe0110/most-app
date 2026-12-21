package docsbot

import (
	"context"
	"fmt"
	"time"
)

// CountFeedbackSince counts the user's feedback requests (an album is one) made
// since the given time; the feedback desk holds the limit.
func (s *Service) CountFeedbackSince(ctx context.Context, user UserID, since time.Time) (int, error) {
	n, err := s.feedback.CountFeedbackSince(ctx, user, since)
	if err != nil {
		return 0, fmt.Errorf("count feedback: %w", err)
	}
	return n, nil
}

// RecordFeedback stores the link between the messages a request left in the
// feedback chat and the user. It does not count the request as sent: a request
// that stopped halfway still leaves a header there, so it is recorded (a reply to
// it must find the user, and the limit must see it) but is not a feedback_sent
// event; the caller tracks that once the whole request is through.
func (s *Service) RecordFeedback(ctx context.Context, user UserID, chatID int64, ids []int) error {
	if err := s.feedback.RecordFeedback(ctx, FeedbackRecord{User: user, ChatID: chatID, MessageIDs: ids}); err != nil {
		return fmt.Errorf("record feedback: %w", err)
	}
	return nil
}

// FeedbackAuthor returns the Telegram id of the user behind a message of the
// feedback chat, or ErrFeedbackNotFound.
func (s *Service) FeedbackAuthor(ctx context.Context, chatID int64, msgID int) (int64, error) {
	tgUser, err := s.feedback.FeedbackAuthor(ctx, chatID, msgID)
	if err != nil {
		return 0, fmt.Errorf("feedback author: %w", err)
	}
	return tgUser, nil
}
