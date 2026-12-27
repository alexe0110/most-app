package docsbot

import (
	"context"
	"fmt"
	"slices"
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

// UploadsRunning reports that an upload of docs other than except is not over yet.
func UploadsRunning(docs []Document, except DocumentID) bool {
	return slices.ContainsFunc(docs, func(d Document) bool { return d.ID != except && !d.BackupStatus.Terminal() })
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
		b, _, err := s.binding(ctx, user)
		if err != nil {
			return StatusView{}, err
		}
		return StatusView{Doc: d, Chosen: b.Provider, Active: b.Active, Account: b.Account}, nil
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
	b, _, err := s.binding(ctx, user)
	if err != nil {
		return StatusView{}, err
	}
	folders := make(map[Category]string)
	historical := make(map[Category]bool)
	allTerminal := true
	for _, l := range lines {
		if !l.BackupStatus.Terminal() {
			allTerminal = false
		}
		class := b.Copy(l)
		if l.InDrive() && class != CopyOwn {
			historical[l.Category] = true
			delete(folders, l.Category)
			continue
		}
		if _, seen := folders[l.Category]; historical[l.Category] || seen || l.Category == "" {
			continue
		}
		fid, err := s.categoryFolder(ctx, user, b, l.Category)
		if err != nil {
			return StatusView{}, err
		}
		if fid != "" {
			folders[l.Category] = fid
		}
	}
	v := StatusView{
		Grouped: true, Message: sm, Lines: lines, FolderByCat: folders, AllTerminal: allTerminal,
		Chosen: b.Provider, Active: b.Active, Account: b.Account,
	}
	if sm.Kind == StatusSingle && len(lines) == 1 {
		if v.Reminder, err = s.cardReminder(ctx, user, lines[0].ID); err != nil {
			return StatusView{}, err
		}
	}
	return v, nil
}

// SetStatusMessageID records the new Telegram message id after the status
// message was re-sent.
func (s *Service) SetStatusMessageID(ctx context.Context, user UserID, id StatusMessageID, messageID int) error {
	if err := s.status.SetMessageID(ctx, user, id, messageID); err != nil {
		return fmt.Errorf("set status message id: %w", err)
	}
	return nil
}

// RetryStatusFailed re-queues every upload of the user's status message that may
// be repeated and returns how many were queued. ErrCloudNotReady when there are
// some, but the connection cannot take them.
func (s *Service) RetryStatusFailed(ctx context.Context, user UserID, id StatusMessageID) (int, error) {
	if _, err := s.status.ByID(ctx, user, id); err != nil {
		return 0, fmt.Errorf("load status message: %w", err)
	}
	docs, err := s.status.DocumentsIn(ctx, user, id)
	if err != nil {
		return 0, fmt.Errorf("list status documents: %w", err)
	}
	b, _, err := s.binding(ctx, user)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, d := range docs {
		if !d.UploadRetryable(b.Provider) {
			continue
		}
		queued, err := s.claimAndRequeue(ctx, user, b, d.ID, CardMessage{})
		if err != nil {
			return n, err
		}
		if queued {
			n++
		}
	}
	return n, nil
}
