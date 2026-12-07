package docsbot

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
)

// OnStorageConnected is the use case of a finished connect of provider. A user
// keeps one cloud at a time: when saving the integration did not make provider
// the chosen cloud (another one was active, see SetStorageProvider), the new
// one is disconnected again and ErrStorageBusy returned. The choice made under
// that guard decides, not a fresh connection check: the old cloud may have been
// revoked since, but the choice still names it. Otherwise it clears the user's
// cached folder ids of provider, so folders are found or created afresh (the
// cloud may now belong to another account); other clouds keep theirs.
func (s *Service) OnStorageConnected(ctx context.Context, user UserID, provider Provider) error {
	st, ok := s.storages[provider]
	if !ok {
		return fmt.Errorf("no storage for provider %q", provider)
	}
	chosen, err := s.repo.StorageProvider(ctx, user)
	if err != nil {
		return fmt.Errorf("storage provider: %w", err)
	}
	if chosen != "" && chosen != provider {
		if err := st.Disconnect(ctx, user); err != nil {
			return fmt.Errorf("disconnect storage %q: %w", provider, err)
		}
		return ErrStorageBusy
	}
	if err := s.folders.DeleteFolders(ctx, user, provider); err != nil {
		return fmt.Errorf("delete folders: %w", err)
	}
	s.track(ctx, Event{User: user, Name: EventDriveConnected, Props: EventProps{Provider: provider}})
	return nil
}

// ActiveStorage returns the user's active cloud: the chosen one while it is
// connected, "" otherwise.
func (s *Service) ActiveStorage(ctx context.Context, user UserID) (Provider, error) {
	return s.activeCloud(ctx, user)
}

// ChosenStorage returns the user's chosen cloud without checking that it is
// connected ("" for none): the one a reconnect or a disconnect is about.
func (s *Service) ChosenStorage(ctx context.Context, user UserID) (Provider, error) {
	p, _, err := s.chosen(ctx, user)
	return p, err
}

// Settings reports the storage connection and the user's document counts for /settings.
func (s *Service) Settings(ctx context.Context, user UserID) (SettingsView, error) {
	chosen, active, err := s.clouds(ctx, user)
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
	view := SettingsView{Storage: active, Chosen: chosen, InlineEnabled: inline}
	var backedUp int
	others := map[Provider]int{}
	for _, c := range counts {
		view.Total += c.Count
		switch c.Status {
		case BackupBackedUp:
			backedUp += c.Count
			switch {
			case active == "": // no cloud counts without an active cloud
			case c.Provider == active:
				view.InDrive += c.Count
			default:
				others[c.Provider] += c.Count
			}
		case BackupFailed:
			view.Failed += c.Count
		}
	}
	// A document in another cloud is not Telegram-only, active cloud or not.
	view.OnlyTelegram = view.Total - backedUp - view.Failed
	view.OtherClouds = otherClouds(others)
	return view, nil
}

// otherClouds lists the non-empty counts sorted by provider, so the screen
// does not reorder between visits.
func otherClouds(byProvider map[Provider]int) []CloudCount {
	var out []CloudCount
	for p, n := range byProvider {
		if n > 0 {
			out = append(out, CloudCount{Provider: p, Count: n})
		}
	}
	slices.SortFunc(out, func(a, b CloudCount) int { return cmp.Compare(a.Provider, b.Provider) })
	return out
}

// Disconnect turns the user's chosen cloud off at their request, cancels the user's pending
// uploads (sync and trash jobs stay: their workers see the disconnect and settle
// the document) and resets stuck documents back to Telegram-only. Provider failures are
// already swallowed below this layer, so a storage error means the local
// integration status was not updated (still active): it is returned before
// anything is cancelled. Without a chosen cloud no cloud is touched.
func (s *Service) Disconnect(ctx context.Context, user UserID) error {
	provider, storage, err := s.chosen(ctx, user)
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
	s.track(ctx, Event{User: user, Name: EventDriveDisconnected, Props: EventProps{Provider: provider}})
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

// ExportAll returns the next page (at most exportLimit) of the user's saved
// documents to resend, after the cursor; the zero cursor starts from the oldest.
func (s *Service) ExportAll(ctx context.Context, user UserID, after ExportCursor) (Export, error) {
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
	if after.IsZero() {
		// The "send more" pages continue one export; count it once.
		s.track(ctx, Event{User: user, Name: EventExport})
	}
	return Export{Docs: docs, Next: next, Remaining: remaining}, nil
}
