package docsbottest

import (
	"cmp"
	"context"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/alexe0110/most-app/internal/docsbot"
)

// SetRemoteID mirrors SetRemoteID: no version check, only a row backed up to provider.
func (r *FakeRepo) SetRemoteID(_ context.Context, user docsbot.UserID, id docsbot.DocumentID, provider docsbot.Provider, remoteID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	d, ok := r.Docs[id]
	if !ok || d.UserID != user || d.BackupProvider != provider {
		return nil
	}
	d.RemoteID = remoteID
	r.Docs[id] = d
	return nil
}

// TransitionSyncStatus mirrors the conditional UPDATE.
func (r *FakeRepo) TransitionSyncStatus(_ context.Context, user docsbot.UserID, id docsbot.DocumentID, change docsbot.SyncTransition) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	d, ok := r.Docs[id]
	if !ok || d.UserID != user || d.SyncStatus != change.From || d.SyncReason != change.FromReason || d.BackupStatus != docsbot.BackupBackedUp ||
		d.RemoteID != change.RemoteID || d.MetaVersion != change.MetaVersion || (change.To == docsbot.SyncOK && d.ContentDirty) ||
		change.Generation != r.Generation {
		return false, nil
	}
	d.SyncStatus, d.SyncReason = change.To, change.Reason
	r.Docs[id] = d
	return true, nil
}

func (r *FakeRepo) SetSyncStatus(_ context.Context, user docsbot.UserID, id docsbot.DocumentID, s docsbot.SyncStatus, reason string) error {
	return r.update(user, id, func(d *docsbot.Document) { d.SyncStatus, d.SyncReason = s, reason })
}

// claim atomically (under the lock) moves the user's saved documents in one of
// the given states to pending and returns their ids, oldest first. It mirrors
// ClaimTransferableDocuments (none, failed) and ClaimFailedDocuments (failed).
func (r *FakeRepo) claim(user docsbot.UserID, from ...docsbot.BackupStatus) []docsbot.DocumentID {
	r.mu.Lock()
	defer r.mu.Unlock()
	var docs []docsbot.Document
	for _, d := range r.SavedFor(user) {
		if slices.Contains(from, d.BackupStatus) && !d.BackupReason.Manual() {
			docs = append(docs, d)
		}
	}
	sort.Slice(docs, func(i, j int) bool { return docs[i].CreatedAt.Before(docs[j].CreatedAt) })
	out := make([]docsbot.DocumentID, 0, len(docs))
	for _, d := range docs {
		d.BackupStatus, d.BackupReason = docsbot.BackupPending, ""
		r.Docs[d.ID] = d
		out = append(out, d.ID)
	}
	return out
}

func (r *FakeRepo) BackupStatusCounts(_ context.Context, user docsbot.UserID) ([]docsbot.BackupStatusCount, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	type group struct {
		status   docsbot.BackupStatus
		reason   docsbot.BackupReason
		provider docsbot.Provider
		account  docsbot.AccountKey
	}
	groups := map[group]int{}
	for _, d := range r.SavedFor(user) {
		groups[group{d.BackupStatus, d.BackupReason, d.BackupProvider, d.BackupAccount}]++
	}
	out := make([]docsbot.BackupStatusCount, 0, len(groups))
	for g, n := range groups {
		out = append(out, docsbot.BackupStatusCount{Status: g.status, Reason: g.reason, Provider: g.provider, Account: g.account, Count: n})
	}
	return out, nil
}

func (r *FakeRepo) SavedForExport(_ context.Context, user docsbot.UserID, after docsbot.ExportCursor, limit int) ([]docsbot.Document, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	docs := r.savedAfter(user, after)
	if len(docs) > limit {
		docs = docs[:limit]
	}
	return docs, nil
}

func (r *FakeRepo) CountSavedAfter(_ context.Context, user docsbot.UserID, after docsbot.ExportCursor) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.savedAfter(user, after)), nil
}

// CopiesToCheck mirrors ListCopiesToCheck.
func (r *FakeRepo) CopiesToCheck(_ context.Context, user docsbot.UserID, q docsbot.CopyQuery) ([]docsbot.Document, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	docs := r.copiesAfter(user, q, q.After)
	if len(docs) > q.Limit {
		docs = docs[:q.Limit]
	}
	return docs, nil
}

// CountCopiesToCheck mirrors CountCopiesToCheck.
func (r *FakeRepo) CountCopiesToCheck(_ context.Context, user docsbot.UserID, q docsbot.CopyQuery) (int, int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.copiesAfter(user, q, docsbot.ExportCursor{})), len(r.copiesAfter(user, q, q.After)), nil
}

// copiesAfter is savedAfter narrowed to the recorded copies q selects.
func (r *FakeRepo) copiesAfter(user docsbot.UserID, q docsbot.CopyQuery, after docsbot.ExportCursor) []docsbot.Document {
	var out []docsbot.Document
	for _, d := range r.savedAfter(user, after) {
		otherAccount := d.RemoteID != "" && d.BackupAccount != "" && q.Account != "" && d.BackupAccount != q.Account
		backedUp := d.InDrive() && d.RemoteID != "" && d.BackupProvider == q.Provider
		independent := d.BackupReason == docsbot.BackupReasonIndependent && q.Provider == docsbot.ProviderYandex
		if (backedUp || independent) && !otherAccount {
			out = append(out, d)
		}
	}
	return out
}

// savedAfter is the user's saved documents after the cursor, ordered by
// (CreatedAt, ID). Times compare at microseconds, as Postgres stores them.
func (r *FakeRepo) savedAfter(user docsbot.UserID, after docsbot.ExportCursor) []docsbot.Document {
	byKey := func(at time.Time, id docsbot.DocumentID, bat time.Time, bid docsbot.DocumentID) int {
		return cmp.Or(at.Truncate(time.Microsecond).Compare(bat.Truncate(time.Microsecond)), strings.Compare(string(id), string(bid)))
	}
	var out []docsbot.Document
	for _, d := range r.SavedFor(user) {
		if after.IsZero() || byKey(d.CreatedAt, d.ID, after.CreatedAt, after.ID) > 0 {
			out = append(out, d)
		}
	}
	slices.SortFunc(out, func(a, b docsbot.Document) int { return byKey(a.CreatedAt, a.ID, b.CreatedAt, b.ID) })
	return out
}

func (r *FakeRepo) DeleteUserData(_ context.Context, user docsbot.UserID) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for id, d := range r.Docs {
		if d.UserID == user {
			delete(r.Docs, id)
		}
	}
	r.Deleted = append(r.Deleted, user)
	return nil
}

var _ docsbot.Folders = (*FakeRepo)(nil)

// folders returns the folder cache of provider; nil for an unknown one.
func (r *FakeRepo) folders(provider docsbot.Provider) map[docsbot.Category]string {
	switch provider {
	case docsbot.ProviderGoogle:
		return r.Folders
	case docsbot.ProviderYandex:
		return r.YandexFolders
	}
	return nil
}

// CategoryFolderID finds folders cached for Account only: an unknown account
// knows none, another account's are not its own.
func (r *FakeRepo) CategoryFolderID(_ context.Context, _ docsbot.UserID, provider docsbot.Provider, account docsbot.AccountKey, cat docsbot.Category) (string, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if account == "" || account != r.Account {
		return "", false, nil
	}
	id, ok := r.folders(provider)[cat]
	return id, ok, nil
}
