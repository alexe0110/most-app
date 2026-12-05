package docsbot

import (
	"context"
	"fmt"
)

// StatusTarget returns the user's open status message if it is still inside the
// grouping window and can absorb another document.
func (s *Service) StatusTarget(ctx context.Context, user UserID) (StatusMessage, bool, error) {
	sm, ok, err := s.status.OpenForUser(ctx, user)
	if err != nil {
		return StatusMessage{}, false, fmt.Errorf("open status message: %w", err)
	}
	if !ok || sm.Closed || s.now().Sub(sm.CreatedAt) >= statusWindow {
		return StatusMessage{}, false, nil
	}
	return sm, true, nil
}

// OpenStatus records a new status message and attaches the document to it.
func (s *Service) OpenStatus(ctx context.Context, user UserID, chatID int64, messageID int, doc DocumentID, kind StatusKind) (StatusMessage, error) {
	sm, err := s.status.Create(ctx, user, chatID, messageID, kind)
	if err != nil {
		return StatusMessage{}, fmt.Errorf("create status message: %w", err)
	}
	if err := s.status.Attach(ctx, user, doc, sm.ID); err != nil {
		return StatusMessage{}, fmt.Errorf("attach document: %w", err)
	}
	return sm, nil
}

// startGroupedUpload opens a transfer status message on an existing Telegram
// message, attaches every already-claimed (pending) document to it, queues each
// upload, and returns the view to render. No ids means nothing to do (ok=false).
// If this fails midway the documents stay pending and the sweeper requeues them.
func (s *Service) startGroupedUpload(ctx context.Context, user UserID, chatID int64, messageID int, ids []DocumentID) (StatusView, bool, error) {
	if len(ids) == 0 {
		return StatusView{}, false, nil
	}
	sm, err := s.status.Create(ctx, user, chatID, messageID, StatusTransfer)
	if err != nil {
		return StatusView{}, false, fmt.Errorf("create transfer status: %w", err)
	}
	for _, id := range ids {
		if err := s.status.Attach(ctx, user, id, sm.ID); err != nil {
			_ = s.status.Close(ctx, user, sm.ID) // best-effort cleanup; keep the original error
			return StatusView{}, false, fmt.Errorf("attach transfer doc: %w", err)
		}
		if err := s.uploads.RequeueUpload(ctx, user, id); err != nil {
			_ = s.status.Close(ctx, user, sm.ID) // best-effort cleanup; keep the original error
			return StatusView{}, false, fmt.Errorf("requeue upload: %w", err)
		}
	}
	v, err := s.StatusViewByID(ctx, user, sm.ID)
	if err != nil {
		return StatusView{}, false, err
	}
	return v, true, nil
}

// AttachStatus adds the document to an existing status message.
func (s *Service) AttachStatus(ctx context.Context, user UserID, doc DocumentID, id StatusMessageID) error {
	if err := s.status.Attach(ctx, user, doc, id); err != nil {
		return fmt.Errorf("attach document: %w", err)
	}
	return nil
}

// CloseStatus stops a status message from absorbing further documents.
func (s *Service) CloseStatus(ctx context.Context, user UserID, id StatusMessageID) error {
	if err := s.status.Close(ctx, user, id); err != nil {
		return fmt.Errorf("close status message: %w", err)
	}
	return nil
}

// StatusView loads what is needed to render the document's status message. A
// document outside any status message yields a non-grouped view.
func (s *Service) StatusView(ctx context.Context, user UserID, doc DocumentID) (StatusView, error) {
	d, err := s.repo.DocumentByID(ctx, user, doc)
	if err != nil {
		return StatusView{}, fmt.Errorf("load document: %w", err)
	}
	if d.StatusMessageID == "" {
		chosen, _, err := s.chosen(ctx, user)
		if err != nil {
			return StatusView{}, err
		}
		return StatusView{Doc: d, Chosen: chosen}, nil
	}
	v, err := s.StatusViewByID(ctx, user, d.StatusMessageID)
	if err != nil {
		return StatusView{}, err
	}
	v.Doc = d
	return v, nil
}

// StatusViewByID loads a status message with its documents. A message that
// belongs to another user is reported as ErrNotFound.
func (s *Service) StatusViewByID(ctx context.Context, user UserID, id StatusMessageID) (StatusView, error) {
	sm, err := s.status.ByID(ctx, user, id)
	if err != nil {
		return StatusView{}, fmt.Errorf("load status message: %w", err)
	}
	lines, err := s.status.DocumentsIn(ctx, user, id)
	if err != nil {
		return StatusView{}, fmt.Errorf("list status documents: %w", err)
	}
	// The documents of a status message go to the chosen cloud, so its folders
	// are the ones to link.
	chosen, _, err := s.chosen(ctx, user)
	if err != nil {
		return StatusView{}, err
	}
	folders := make(map[Category]string)
	allTerminal := true
	for _, l := range lines {
		if !l.BackupStatus.Terminal() {
			allTerminal = false
		}
		if _, seen := folders[l.Category]; seen || l.Category == "" {
			continue
		}
		fid, err := s.categoryFolder(ctx, user, chosen, l.Category)
		if err != nil {
			return StatusView{}, err
		}
		if fid != "" {
			folders[l.Category] = fid
		}
	}
	return StatusView{Grouped: true, Message: sm, Lines: lines, FolderByCat: folders, AllTerminal: allTerminal, Chosen: chosen}, nil
}

// SetStatusMessageID records the new Telegram message id after the status
// message was re-sent.
func (s *Service) SetStatusMessageID(ctx context.Context, user UserID, id StatusMessageID, messageID int) error {
	if err := s.status.SetMessageID(ctx, user, id, messageID); err != nil {
		return fmt.Errorf("set status message id: %w", err)
	}
	return nil
}

// RetryStatusFailed re-queues every failed upload of the user's status message
// and returns how many were queued.
func (s *Service) RetryStatusFailed(ctx context.Context, user UserID, id StatusMessageID) (int, error) {
	v, err := s.StatusViewByID(ctx, user, id)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, d := range v.Lines {
		if d.BackupStatus != BackupFailed {
			continue
		}
		queued, err := s.claimAndRequeue(ctx, user, d.ID)
		if err != nil {
			return n, err
		}
		if queued {
			n++
		}
	}
	return n, nil
}
