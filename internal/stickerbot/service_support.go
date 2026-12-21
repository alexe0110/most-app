package stickerbot

import (
	"context"
	"fmt"
	"time"
)

// CountFeedbackSince counts the user's support requests (an album is one) made
// since the given time; the support desk holds the limit.
func (s *Service) CountFeedbackSince(ctx context.Context, user UserID, since time.Time) (int, error) {
	n, err := s.feedback.CountFeedbackSince(ctx, user, since)
	if err != nil {
		return 0, fmt.Errorf("count feedback: %w", err)
	}
	return n, nil
}

// RecordFeedback stores the links between the messages a request left in the
// support chat and the user, and drops the links past FeedbackRetention in the
// same write. A request that stopped halfway is recorded too: a reply to what
// reached the chat must find the user, and the limit must see it.
func (s *Service) RecordFeedback(ctx context.Context, user UserID, chatID int64, ids []int) error {
	rec := FeedbackRecord{User: user, ChatID: chatID, MessageIDs: ids}
	if err := s.feedback.RecordFeedback(ctx, rec, s.now().Add(-FeedbackRetention)); err != nil {
		return fmt.Errorf("record feedback: %w", err)
	}
	return nil
}

// FeedbackAuthor returns the Telegram id of the user behind a message of the
// support chat, or ErrFeedbackNotFound. It only reads: a deleted user is not
// found and never recreated.
func (s *Service) FeedbackAuthor(ctx context.Context, chatID int64, msgID int) (int64, error) {
	tgUser, err := s.feedback.FeedbackAuthor(ctx, chatID, msgID)
	if err != nil {
		return 0, fmt.Errorf("feedback author: %w", err)
	}
	return tgUser, nil
}

// Receipts lists the user's own newest payments, MaxReceipts at most, for
// payment support to pick from.
func (s *Service) Receipts(ctx context.Context, u User) ([]Receipt, error) {
	rs, err := s.repo.Receipts(ctx, u.ID, MaxReceipts)
	if err != nil {
		return nil, fmt.Errorf("list receipts: %w", err)
	}
	return rs, nil
}

// Receipt reads one of the user's own payments again, as it stands now;
// ErrNotFound if the charge is not linked to them.
func (s *Service) Receipt(ctx context.Context, u User, chargeID string) (Receipt, error) {
	r, err := s.repo.Receipt(ctx, u.ID, chargeID)
	if err != nil {
		return Receipt{}, fmt.Errorf("receipt: %w", err)
	}
	return r, nil
}
