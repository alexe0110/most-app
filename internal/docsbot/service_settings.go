package docsbot

import (
	"context"
	"errors"
	"fmt"
)

// OnDriveConnected is the use case of a finished storage connect. It clears the
// user's cached Drive folder ids, so folders are found or created afresh (the
// storage may now belong to another account).
func (s *Service) OnDriveConnected(ctx context.Context, user UserID) error {
	if err := s.folders.DeleteAllFolders(ctx, user); err != nil {
		return fmt.Errorf("delete all folders: %w", err)
	}
	s.track(ctx, Event{User: user, Name: EventDriveConnected})
	return nil
}

// DriveConnected reports whether the user's cloud storage is connected.
func (s *Service) DriveConnected(ctx context.Context, user UserID) (bool, error) {
	active, err := s.activeCloud(ctx, user)
	if err != nil {
		return false, err
	}
	return active != "", nil
}

// Settings reports the storage connection and the user's document counts for /settings.
func (s *Service) Settings(ctx context.Context, user UserID) (SettingsView, error) {
	active, err := s.activeCloud(ctx, user)
	if err != nil {
		return SettingsView{}, err
	}
	counts, err := s.repo.BackupStatusCounts(ctx, user)
	if err != nil {
		return SettingsView{}, fmt.Errorf("backup status counts: %w", err)
	}
	inline, err := s.repo.InlineEnabled(ctx, user)
	if err != nil {
		return SettingsView{}, fmt.Errorf("inline enabled: %w", err)
	}
	view := SettingsView{DriveConnected: active != "", InlineEnabled: inline}
	for _, c := range counts {
		view.Total += c.Count
		switch c.Status {
		case BackupBackedUp:
			view.InDrive += c.Count
		case BackupFailed:
			view.Failed += c.Count
		}
	}
	view.OnlyTelegram = view.Total - view.InDrive - view.Failed
	return view, nil
}

// Disconnect turns cloud storage off at the user's request, cancels the user's pending
// uploads (sync and trash jobs stay: their workers see the disconnect and settle
// the document) and resets stuck documents back to Telegram-only. Google failures are
// already swallowed below this layer, so a storage error means the local
// integration status was not updated (still active): it is returned before
// anything is cancelled.
func (s *Service) Disconnect(ctx context.Context, user UserID) error {
	_, storage, err := s.chosen(ctx, user)
	if err != nil {
		return err
	}
	if storage != nil {
		if err := storage.Disconnect(ctx, user); err != nil {
			return fmt.Errorf("disconnect storage: %w", err)
		}
	}
	if err := s.jobs.CancelUploads(ctx, user); err != nil {
		return fmt.Errorf("cancel uploads: %w", err)
	}
	if err := s.repo.ResetPendingUploads(ctx, user); err != nil {
		return fmt.Errorf("reset pending uploads: %w", err)
	}
	s.track(ctx, Event{User: user, Name: EventDriveDisconnected})
	return nil
}

// DeleteAllData revokes storage access, cancels all pending jobs and deletes all of
// the user's data, then soft-deletes the user. A failing revoke does not block
// the deletion: it is reported afterwards as ErrRevokeIncomplete, which callers
// treat as success.
func (s *Service) DeleteAllData(ctx context.Context, user UserID) error {
	var revokeErr error
	for _, st := range s.storages {
		revokeErr = errors.Join(revokeErr, st.Revoke(ctx, user))
	}
	if err := s.jobs.CancelUserJobs(ctx, user); err != nil {
		return fmt.Errorf("cancel jobs: %w", err)
	}
	if err := s.repo.DeleteUserData(ctx, user); err != nil {
		return fmt.Errorf("delete user data: %w", err)
	}
	// Anonymous: the user's own events went with their data, and this row keeps the
	// deletion countable.
	s.track(ctx, Event{Name: EventDataDeleted})
	if revokeErr != nil {
		return fmt.Errorf("revoke storage access: %w: %w", ErrRevokeIncomplete, revokeErr)
	}
	return nil
}

// ExportAll returns the user's saved documents (capped at exportLimit) to resend.
func (s *Service) ExportAll(ctx context.Context, user UserID) (Export, error) {
	total, err := s.repo.CountSaved(ctx, user)
	if err != nil {
		return Export{}, fmt.Errorf("count saved: %w", err)
	}
	docs, err := s.repo.SavedForExport(ctx, user, exportLimit)
	if err != nil {
		return Export{}, fmt.Errorf("list for export: %w", err)
	}
	s.track(ctx, Event{User: user, Name: EventExport})
	return Export{Docs: docs, Total: total, Truncated: total > exportLimit}, nil
}
