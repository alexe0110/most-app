package docsbot

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
)

// ActiveStorage returns the user's active cloud: the chosen one while it is
// connected, "" otherwise.
func (s *Service) ActiveStorage(ctx context.Context, user UserID) (Provider, error) {
	b, _, err := s.binding(ctx, user)
	return b.Cloud(), err
}

// ChosenStorage returns the user's chosen cloud without checking that it is
// connected ("" for none): the one a reconnect or a disconnect is about.
func (s *Service) ChosenStorage(ctx context.Context, user UserID) (Provider, error) {
	b, _, err := s.binding(ctx, user)
	return b.Provider, err
}

// NotificationBinding returns the live connection for fencing delayed notices.
func (s *Service) NotificationBinding(ctx context.Context, user UserID) (Binding, error) {
	return s.repo.CloudBinding(ctx, user)
}

// Settings reports the storage connection and the user's document counts for /settings.
func (s *Service) Settings(ctx context.Context, user UserID) (SettingsView, error) {
	b, _, err := s.binding(ctx, user)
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
	view := SettingsView{Storage: b.Cloud(), Chosen: b.Provider, AccountUnknown: b.Active && b.Account == "", InlineEnabled: inline}
	others := map[Provider]int{}
	for _, c := range counts {
		view.Total += c.Count
		if checkable(b, c.document()) {
			view.Checkable += c.Count
		}
		switch {
		case c.document().Lost():
			view.Missing += c.Count
			if b.CanUpload() && b.Copy(c.document()) == CopyOwn { // as claimAndRequeue decides
				view.Restorable += c.Count
			}
		case c.Status == BackupBackedUp || c.Reason == BackupReasonIndependent:
			view.addCopies(b, c, others)
		case c.Reason == BackupReasonManual || c.Reason == BackupReasonUncertain || c.Status == BackupUploading && b.Cloud() == ProviderYandex:
			view.Unknown += c.Count
			view.addRetryable(b, c)
		default:
			view.addTelegramOnly(b, c)
		}
	}
	view.OtherClouds = otherClouds(others, b.Provider)
	return view, nil
}

// addCopies counts documents with a recorded copy: in the active cloud, or, by
// provider, in others.
func (v *SettingsView) addCopies(b Binding, c BackupStatusCount, others map[Provider]int) {
	// Legacy independent acknowledgements have no recorded account.
	if c.Reason == BackupReasonIndependent {
		c.Provider = ProviderYandex
	}
	if c.Provider != b.Cloud() {
		others[c.Provider] += c.Count
		return
	}
	if b.Classify(c.Provider, c.Account) == CopyOtherAccount {
		v.OtherAccount += c.Count
		return
	}
	// Own and unverified copies alike: a copy recorded in the active cloud. An
	// unknown account is not proof that it is gone or another's; the card or an
	// explicit check settles it.
	v.InDrive += c.Count
}

// addTelegramOnly counts documents without a copy, and those of them on their
// way to the cloud, failed, or ready to be uploaded.
func (v *SettingsView) addTelegramOnly(b Binding, c BackupStatusCount) {
	v.OnlyTelegram += c.Count
	switch c.Status {
	case BackupPending, BackupUploading:
		v.Pending += c.Count
	case BackupFailed:
		v.Failed += c.Count
		v.addRetryable(b, c)
	case BackupNone:
		if b.CanUpload() {
			v.Uploadable += c.Count
		}
	}
}

// addRetryable counts documents whose upload the retry button would repeat.
func (v *SettingsView) addRetryable(b Binding, c BackupStatusCount) {
	if b.CanUpload() && c.document().UploadRetryable(b.Provider) {
		v.Retryable += c.Count
		v.Uploadable += c.Count
	}
}

// otherClouds lists the non-empty counts, the chosen cloud (without access) first
// and the rest by provider, so the screen does not reorder between visits.
func otherClouds(byProvider map[Provider]int, chosen Provider) []CloudCount {
	var out []CloudCount
	for p, n := range byProvider {
		if n > 0 {
			out = append(out, CloudCount{Provider: p, Count: n})
		}
	}
	slices.SortFunc(out, func(a, b CloudCount) int {
		switch chosen {
		case a.Provider:
			return -1
		case b.Provider:
			return 1
		}
		return cmp.Compare(a.Provider, b.Provider)
	})
	return out
}

// Disconnect turns the chosen cloud off. The storage adapter atomically
// applies the status, cancels queued uploads and resets pending documents.
func (s *Service) Disconnect(ctx context.Context, user UserID) error {
	_, storage, err := s.binding(ctx, user)
	if err != nil {
		return err
	}
	if storage == nil {
		return nil
	}
	if err := storage.Disconnect(ctx, user); err != nil {
		return fmt.Errorf("disconnect storage: %w", err)
	}
	return nil
}

// DeleteAllData revokes access to every cloud (a storage without an integration
// does nothing), cancels all pending jobs and deletes all of the user's data,
// then soft-deletes the user. A failing revoke does not block the deletion: it is
// reported afterwards as ErrRevokeIncomplete, which callers treat as success.
func (s *Service) DeleteAllData(ctx context.Context, user UserID) error {
	var revokeErr error
	for _, st := range s.storages {
		revokeErr = errors.Join(revokeErr, st.Revoke(ctx, user))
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

// ExportAll returns the next page (at most exportLimit) of the user's saved
// documents to resend, after the cursor; the zero cursor starts from the oldest.
func (s *Service) ExportAll(ctx context.Context, user UserID, after ExportCursor) (Export, error) {
	return s.exportPage(ctx, user, after, after.IsZero())
}

// ContinueExport fetches another page, including a retry from the zero cursor.
func (s *Service) ContinueExport(ctx context.Context, user UserID, after ExportCursor) (Export, error) {
	return s.exportPage(ctx, user, after, false)
}

func (s *Service) exportPage(ctx context.Context, user UserID, after ExportCursor, track bool) (Export, error) {
	docs, err := s.repo.SavedForExport(ctx, user, after, exportLimit)
	if err != nil {
		return Export{}, fmt.Errorf("list for export: %w", err)
	}
	next := after
	if n := len(docs); n > 0 {
		next = ExportCursor{CreatedAt: docs[n-1].CreatedAt, ID: docs[n-1].ID}
	}
	remaining, err := s.repo.CountSavedAfter(ctx, user, next)
	if err != nil {
		return Export{}, fmt.Errorf("count saved after: %w", err)
	}
	if track {
		// The "send more" pages continue one export; count it once.
		s.track(ctx, Event{User: user, Name: EventExport})
	}
	return Export{Docs: docs, Next: next, Remaining: remaining}, nil
}
