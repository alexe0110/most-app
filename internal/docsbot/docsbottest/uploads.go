package docsbottest

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/alexe0110/most-app/internal/docsbot"
)

// FakeUploads records enqueued uploads and, like the real transactions, writes
// the document changes together with their jobs.
type FakeUploads struct {
	mu         sync.Mutex
	Repo       *FakeRepo
	Status     *FakeStatus // where StartGroupedUpload and a retry from a card open their message; NewCloudsService sets the service's one
	Calls      []docsbot.DocumentID
	Requeued   []docsbot.DocumentID // upload jobs of saved documents: requeued, retried, grouped
	EnqueueErr error                // returned by SaveChosen for a queued upload before anything changes, like a failed tx
	Err        error                // returned by RetryUpload and StartGroupedUpload before anything changes, like a failed tx
}

// SaveChosen mirrors the transaction: it either applies the whole choice or, on
// EnqueueErr for a queued upload, changes nothing. Repo.mu stands for the owner
// lock, under which a still-blank title gets PickAutoTitle; a title set
// meanwhile is kept and returned.
func (u *FakeUploads) SaveChosen(_ context.Context, c docsbot.SaveChoice) (string, bool, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.EnqueueErr != nil && c.Backup == docsbot.BackupPending {
		return "", false, u.EnqueueErr
	}
	if u.Repo == nil {
		// A bare FakeUploads accepts every choice and changes nothing; the title
		// is the one an empty catalog would give.
		if c.TitleBase == "" {
			return "", true, nil
		}
		return docsbot.PickAutoTitle(c.TitleBase, c.ID, nil), true, nil
	}
	u.Repo.mu.Lock()
	defer u.Repo.mu.Unlock()
	d, ok := u.Repo.Docs[c.ID]
	if !ok || d.UserID != c.User || d.Status != docsbot.StatusPending {
		return "", false, nil
	}
	if c.TitleBase != "" && strings.TrimSpace(d.Title) == "" {
		d.Title = docsbot.PickAutoTitle(c.TitleBase, c.ID, u.Repo.takenAutoTitlesLocked(c.User, c.Category, c.TitleBase))
		d.MetaVersion++
	}
	d.Category, d.Status = c.Category, docsbot.StatusSaved
	if c.Backup != docsbot.BackupNone {
		d.BackupStatus = c.Backup
	}
	if c.Backup == docsbot.BackupPending {
		u.Calls = append(u.Calls, c.ID)
	}
	u.Repo.Docs[c.ID] = d
	if u.Repo.Updated == nil {
		u.Repo.Updated = map[docsbot.DocumentID]time.Time{}
	}
	u.Repo.Updated[c.ID] = time.Now()
	return d.Title, true, nil
}

// RequeueUpload records the call; like the real one it leaves backup_status alone.
func (u *FakeUploads) RequeueUpload(_ context.Context, _ docsbot.UserID, id docsbot.DocumentID) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.Requeued = append(u.Requeued, id)
	return nil
}

// RetryUpload mirrors the transaction: the claim and the job, or, on Err or when
// the connection is not the one ctx expects any more, nothing. With a card, the
// document moves to a single status message on it, unless another upload of its
// present one is running.
func (u *FakeUploads) RetryUpload(ctx context.Context, user docsbot.UserID, id docsbot.DocumentID, card docsbot.CardMessage) (bool, error) {
	if u.Err != nil {
		return false, u.Err
	}
	if err := u.fence(ctx, user); err != nil {
		return false, err
	}
	b, _ := docsbot.ExpectedBinding(ctx)
	if !u.Repo.claimFailed(user, id, b.Cloud()) {
		return false, nil
	}
	if card != (docsbot.CardMessage{}) {
		if err := u.trackOnCard(ctx, user, id, card); err != nil {
			return false, err
		}
	}
	u.requeued(id)
	return true, nil
}

func (u *FakeUploads) trackOnCard(ctx context.Context, user docsbot.UserID, id docsbot.DocumentID, card docsbot.CardMessage) error {
	if u.Status == nil {
		return errors.New("FakeUploads.Status is not set")
	}
	doc, err := u.Repo.DocumentByID(ctx, user, id)
	if err != nil {
		return err
	}
	if doc.StatusMessageID != "" {
		docs, err := u.Status.DocumentsIn(ctx, user, doc.StatusMessageID)
		if err != nil || docsbot.UploadsRunning(docs, id) {
			return err
		}
	}
	sm, err := u.Status.Create(ctx, user, card.ChatID, card.MessageID, docsbot.StatusSingle)
	if err != nil {
		return err
	}
	return u.Status.Attach(ctx, user, id, sm.ID)
}

// fence fails with ErrBindingChanged when the connection is not the one ctx
// expects any more.
func (u *FakeUploads) fence(ctx context.Context, user docsbot.UserID) error {
	want, ok := docsbot.ExpectedBinding(ctx)
	if !ok {
		return nil
	}
	got, err := u.Repo.CloudBinding(ctx, user)
	if err != nil {
		return err
	}
	if !got.Active || got != want {
		return docsbot.ErrBindingChanged
	}
	return nil
}

// StartGroupedUpload mirrors the transaction: the claim, the transfer status
// message, the attachments and the jobs, or, on Err or when the connection is
// not the one ctx expects any more, nothing.
func (u *FakeUploads) StartGroupedUpload(ctx context.Context, g docsbot.GroupedUpload) (docsbot.StatusMessageID, bool, error) {
	if u.Err != nil {
		return "", false, u.Err
	}
	if u.Status == nil {
		return "", false, errors.New("FakeUploads.Status is not set")
	}
	if err := u.fence(ctx, g.User); err != nil {
		return "", false, err
	}
	var from []docsbot.BackupStatus
	switch g.Claim {
	case docsbot.ClaimNotBackedUp:
		from = []docsbot.BackupStatus{docsbot.BackupNone, docsbot.BackupFailed}
	case docsbot.ClaimFailedUploads:
		from = []docsbot.BackupStatus{docsbot.BackupFailed}
	default:
		return "", false, fmt.Errorf("unknown grouped claim %q", g.Claim)
	}
	b, _ := docsbot.ExpectedBinding(ctx)
	ids := u.Repo.claim(g.User, b.Cloud(), from...)
	if len(ids) == 0 {
		return "", false, nil
	}
	sm, err := u.Status.Create(ctx, g.User, g.ChatID, g.MessageID, docsbot.StatusTransfer)
	if err != nil {
		return "", false, err
	}
	for _, id := range ids {
		if err := u.Status.Attach(ctx, g.User, id, sm.ID); err != nil {
			return "", false, err
		}
		u.requeued(id)
	}
	return sm.ID, true, nil
}

func (u *FakeUploads) requeued(id docsbot.DocumentID) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.Requeued = append(u.Requeued, id)
}

// FakeSyncs is a docsbot.Syncs over FakeRepo that mirrors the SQL decisions:
// a document backed up to the given cloud with a live file goes sync-pending and
// a job is recorded.
type FakeSyncs struct {
	mu      sync.Mutex
	Repo    *FakeRepo
	Jobs    []docsbot.DocumentID // sync jobs enqueued
	Trashes []string             // remote ids queued for trashing
	Err     error                // returned by every method when set
}

var _ docsbot.Syncs = (*FakeSyncs)(nil)

// inCloud reports whether d is backed up to a copy the binding acts on, as the
// SQL predicate of the Syncs queries decides.
func inCloud(d docsbot.Document, cloud docsbot.Binding) bool {
	return cloud.Acts(d) && d.BackupStatus == docsbot.BackupBackedUp
}

func (s *FakeSyncs) change(user docsbot.UserID, id docsbot.DocumentID, cloud docsbot.Binding, fn func(*docsbot.Document)) (bool, error) {
	if s.Err != nil {
		return false, s.Err
	}
	s.Repo.mu.Lock()
	defer s.Repo.mu.Unlock()
	d, ok := s.Repo.Docs[id]
	if !ok || d.UserID != user {
		return false, docsbot.ErrNotFound
	}
	fn(&d)
	d.MetaVersion++
	queued := inCloud(d, cloud) && d.SyncStatus != docsbot.SyncMissing &&
		(d.SyncReason != docsbot.SyncReasonUncertain || d.PlaceRepeatable())
	if queued {
		d.SyncStatus = docsbot.SyncPending
		if d.SyncReason != docsbot.SyncReasonInFlight {
			d.SyncReason = ""
		}
	}
	s.Repo.Docs[id] = d
	if queued {
		s.addJob(id)
	}
	return queued, nil
}

func (s *FakeSyncs) addJob(id docsbot.DocumentID) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Jobs = append(s.Jobs, id)
}

func (s *FakeSyncs) SetTitle(_ context.Context, user docsbot.UserID, id docsbot.DocumentID, title string, cloud docsbot.Binding) (bool, error) {
	return s.change(user, id, cloud, func(d *docsbot.Document) { d.Title = title })
}

func (s *FakeSyncs) SetCategory(_ context.Context, user docsbot.UserID, id docsbot.DocumentID, cat docsbot.Category, cloud docsbot.Binding) (bool, error) {
	return s.change(user, id, cloud, func(d *docsbot.Document) { d.Category = cat })
}

func (s *FakeSyncs) MarkBackedUp(_ context.Context, user docsbot.UserID, id docsbot.DocumentID, up docsbot.BackedUp) (bool, error) {
	if s.Err != nil {
		return false, s.Err
	}
	s.Repo.mu.Lock()
	defer s.Repo.mu.Unlock()
	d, ok := s.Repo.Docs[id]
	if !ok || d.UserID != user {
		return false, docsbot.ErrNotFound
	}
	if up.Generation != s.Repo.Generation {
		return false, docsbot.ErrBindingChanged
	}
	d.BackupStatus, d.RemoteID, d.BackupProvider = docsbot.BackupBackedUp, up.RemoteID, up.Provider
	d.BackupAccount = s.Repo.Account
	if up.Pages > 0 {
		d.PageCount = up.Pages
	}
	queued := up.NeedsPlacement || d.MetaVersion != up.StartVersion
	if queued {
		d.SyncStatus, d.SyncReason = docsbot.SyncPending, ""
	}
	s.Repo.Docs[id] = d
	if queued {
		s.addJob(id)
	}
	return queued, nil
}

// ReplaceContent mirrors ReplaceDocumentContent: the guarded update, the unique
// (user, file) constraint, and the sync job for a backed-up document.
func (s *FakeSyncs) ReplaceContent(_ context.Context, user docsbot.UserID, id docsbot.DocumentID, in docsbot.IncomingFile, cloud docsbot.Binding) (bool, error) {
	if s.Err != nil {
		return false, s.Err
	}
	s.Repo.mu.Lock()
	defer s.Repo.mu.Unlock()
	d, ok := s.Repo.Docs[id]
	if !ok || d.UserID != user ||
		d.BackupStatus == docsbot.BackupPending || d.BackupStatus == docsbot.BackupUploading ||
		d.SyncStatus == docsbot.SyncPending || d.SyncStatus == docsbot.SyncMissing {
		return false, nil
	}
	for _, o := range s.Repo.Docs {
		if o.ID != id && o.UserID == user && o.TgFileUniqueID == in.FileUniqueID {
			return false, docsbot.ErrDuplicateFile
		}
	}
	d.Kind, d.TgFileID, d.TgFileUniqueID, d.FileSize, d.MIME, d.PageCount = in.Kind, in.FileID, in.FileUniqueID, in.FileSize, in.MIME, in.PageCount
	d.Width, d.Height = in.Width, in.Height
	d.MetaVersion++
	backedUp := inCloud(d, cloud)
	d.ContentDirty = backedUp
	if backedUp {
		d.SyncStatus, d.SyncReason = docsbot.SyncPending, ""
	}
	s.Repo.Docs[id] = d
	if backedUp {
		s.addJob(id)
	}
	return true, nil
}

func (s *FakeSyncs) RetrySync(_ context.Context, user docsbot.UserID, id docsbot.DocumentID) (bool, error) {
	if s.Err != nil {
		return false, s.Err
	}
	s.Repo.mu.Lock()
	defer s.Repo.mu.Unlock()
	d, ok := s.Repo.Docs[id]
	if !ok || d.UserID != user || !d.SyncRetryable() {
		return false, nil
	}
	d.SyncStatus, d.SyncReason = docsbot.SyncPending, ""
	s.Repo.Docs[id] = d
	s.addJob(id)
	return true, nil
}

func (s *FakeSyncs) DeleteDocument(_ context.Context, user docsbot.UserID, id docsbot.DocumentID, cloud docsbot.Binding) (docsbot.Deleted, error) {
	if s.Err != nil {
		return docsbot.Deleted{}, s.Err
	}
	s.Repo.mu.Lock()
	defer s.Repo.mu.Unlock()
	d, ok := s.Repo.Docs[id]
	if !ok || d.UserID != user {
		return docsbot.Deleted{}, docsbot.ErrNotFound
	}
	delete(s.Repo.Docs, id)
	if d.SyncReason == docsbot.SyncReasonInFlight || d.SyncReason == docsbot.SyncReasonUncertain ||
		d.BackupStatus == docsbot.BackupUploading || d.BackupReason == docsbot.BackupReasonUncertain {
		return docsbot.Deleted{RemoteKept: true, Provider: d.BackupProvider, Unconfirmed: true}, nil
	}
	if d.BackupReason.Manual() {
		return docsbot.Deleted{RemoteKept: true, Provider: docsbot.ProviderYandex}, nil
	}
	if d.BackupStatus != docsbot.BackupBackedUp || d.RemoteID == "" || d.SyncStatus == docsbot.SyncMissing {
		return docsbot.Deleted{}, nil
	}
	if !inCloud(d, cloud) {
		other := cloud.Active && cloud.Copy(d) == docsbot.CopyOtherAccount
		return docsbot.Deleted{RemoteKept: true, Provider: d.BackupProvider, OtherAccount: other}, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Trashes = append(s.Trashes, d.RemoteID)
	return docsbot.Deleted{}, nil
}

func (s *FakeSyncs) RequeueSync(_ context.Context, _ docsbot.UserID, id docsbot.DocumentID) error {
	if s.Err != nil {
		return s.Err
	}
	s.addJob(id)
	return nil
}

func (s *FakeSyncs) ClaimRemoteSync(_ context.Context, user docsbot.UserID, doc docsbot.Document) (bool, error) {
	if s.Err != nil {
		return false, s.Err
	}
	s.Repo.mu.Lock()
	defer s.Repo.mu.Unlock()
	d, ok := s.Repo.Docs[doc.ID]
	if !ok || d.UserID != user || d.MetaVersion != doc.MetaVersion || d.RemoteID != doc.RemoteID ||
		d.SyncStatus != doc.SyncStatus || d.SyncStatus != docsbot.SyncPending || d.SyncReason != doc.SyncReason || d.BackupAccount != doc.BackupAccount ||
		d.BackupProvider != doc.BackupProvider || d.BackupStatus != docsbot.BackupBackedUp ||
		d.SyncReason == docsbot.SyncReasonUncertain || d.SyncReason == docsbot.SyncReasonInFlight && !d.PlaceRepeatable() {
		return false, nil
	}
	d.SyncStatus, d.SyncReason = docsbot.SyncPending, docsbot.SyncReasonInFlight
	s.Repo.Docs[doc.ID] = d
	return true, nil
}

func (s *FakeSyncs) CompleteRemoteSync(ctx context.Context, user docsbot.UserID, doc docsbot.Document, outcome docsbot.RemoteSyncOutcome) (docsbot.Document, error) {
	if s.Err != nil {
		return docsbot.Document{}, s.Err
	}
	s.Repo.mu.Lock()
	defer s.Repo.mu.Unlock()
	if b, ok := docsbot.ExpectedBinding(ctx); ok && (b.Generation != s.Repo.Generation || b.Provider != s.Repo.Chosen) {
		return docsbot.Document{}, docsbot.ErrBindingChanged
	}
	d, ok := s.Repo.Docs[doc.ID]
	if !ok || d.UserID != user || d.SyncReason != docsbot.SyncReasonInFlight ||
		d.RemoteID != doc.RemoteID || d.BackupAccount != doc.BackupAccount || d.BackupProvider != doc.BackupProvider {
		return docsbot.Document{}, docsbot.ErrNotFound
	}
	d.RemoteID, d.SyncStatus, d.SyncReason = outcome.RemoteID, outcome.Status, outcome.Reason
	if d.MetaVersion != doc.MetaVersion && outcome.Reason != docsbot.SyncReasonUncertain {
		d.SyncStatus, d.SyncReason = docsbot.SyncPending, ""
		if outcome.Status != docsbot.SyncPending {
			s.addJob(doc.ID)
		}
	} else if outcome.Status == docsbot.SyncOK {
		d.ContentDirty = false
	}
	s.Repo.Docs[d.ID] = d
	return d, nil
}
