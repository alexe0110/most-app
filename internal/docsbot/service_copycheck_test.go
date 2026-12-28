package docsbot_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/docsbottest"
)

// copyCloud answers FileExists and Owner per remote id ("" error, present
// unless listed in gone) and records every call. onCall runs inside each
// lookup with its context; a lookup whose context ended fails with its error,
// as a real adapter does.
type copyCloud struct {
	docsbottest.FakeStorage
	mu    sync.Mutex
	gone  map[string]bool
	errs  map[string]error
	owner docsbot.AccountKey
	// names are the names of the files, by remote id. As on Yandex Disk, a file asked
	// for under another name is not recognized.
	names  map[string]string
	calls  []string
	onCall func(ctx context.Context, n int)
}

func (c *copyCloud) lookup(ctx context.Context, op, remoteID string) error {
	c.mu.Lock()
	c.calls = append(c.calls, op+":"+remoteID)
	n, hook := len(c.calls), c.onCall
	c.mu.Unlock()
	if hook != nil {
		hook(ctx, n)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return c.errs[remoteID]
}

func (c *copyCloud) FileExists(ctx context.Context, _ docsbot.UserID, p docsbot.Placement) (bool, error) {
	if err := c.lookup(ctx, "exists", p.RemoteID); err != nil {
		return false, err
	}
	if name, ok := c.names[p.RemoteID]; ok && name != p.Name {
		return false, docsbot.ErrStorageManual
	}
	return !c.gone[p.RemoteID], nil
}

func (c *copyCloud) Owner(ctx context.Context, _ docsbot.UserID, f docsbot.RemoteRef) (docsbot.AccountKey, error) {
	if err := c.lookup(ctx, "owner", f.RemoteID); err != nil {
		return "", err
	}
	if c.gone[f.RemoteID] {
		return "", docsbot.ErrRemoteMissing
	}
	if c.owner == "" {
		return docsbottest.AccountA, nil
	}
	return c.owner, nil
}

func (c *copyCloud) Calls() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.calls...)
}

// checkEnv is a Service over one active cloud and a clock the test moves.
type checkEnv struct {
	svc   *docsbot.Service
	repo  *docsbottest.FakeRepo
	cloud *copyCloud
	now   time.Time
}

func newCheckEnv(t *testing.T, provider docsbot.Provider, cloud *copyCloud) *checkEnv {
	t.Helper()
	cloud.IsConnected = true
	e := &checkEnv{repo: docsbottest.NewFakeRepo(), cloud: cloud, now: time.Date(2026, 12, 21, 9, 32, 0, 0, time.UTC)}
	e.repo.Chosen = provider
	e.svc = docsbottest.NewCloudsService(e.repo, docsbot.Storages{provider: cloud}, docsbottest.Ports{
		Files: docsbottest.FakeFiles{}, Uploads: &docsbottest.FakeUploads{Repo: e.repo}, Folders: e.repo,
		Status: docsbottest.NewFakeStatus(e.repo), Syncs: &docsbottest.FakeSyncs{Repo: e.repo},
	}, docsbot.WithClock(func() time.Time { return e.now }), docsbot.WithLocation(time.FixedZone("UTC+5", 5*60*60)))
	return e
}

// seed stores n copies r0..r<n-1> in the chosen cloud, oldest first; mod
// adjusts each before it is stored.
func (e *checkEnv) seed(n int, mod func(i int, d *docsbot.Document)) []docsbot.Document {
	out := make([]docsbot.Document, 0, n)
	for i := range n {
		d := docsbot.Document{
			UserID: user, Status: docsbot.StatusSaved, Category: docsbot.CatOther, Title: fmt.Sprintf("Документ %d", i),
			BackupStatus: docsbot.BackupBackedUp, BackupProvider: e.repo.Chosen, RemoteID: fmt.Sprintf("r%d", i), SyncStatus: docsbot.SyncOK,
		}
		if mod != nil {
			mod(i, &d)
		}
		if d.BackupAccount == "-" {
			out = append(out, e.repo.SeedUnverified(d))
			continue
		}
		out = append(out, e.repo.Seed(d))
	}
	return out
}

// unverified marks a seeded copy as made before accounts were known.
func unverified(_ int, d *docsbot.Document) { d.BackupAccount = "-" }

func TestService_CheckCopies(t *testing.T) {
	const google, yandex = docsbot.ProviderGoogle, docsbot.ProviderYandex
	netErr := errors.New("status 429")
	tests := []struct {
		name      string
		provider  docsbot.Provider
		n         int
		mod       func(i int, d *docsbot.Document)
		cloud     *copyCloud
		want      docsbot.CopyCheck // counts, Stop, Total, Remaining
		wantCalls []string
		wantSync  map[int]docsbot.SyncStatus // rows after the check, by seed index
		again     bool                       // pressed a second time within the minute; want is that press
	}{
		{"a page is five copies, the rest is left", google, 7, nil, &copyCloud{},
			docsbot.CopyCheck{Present: 5, Total: 7, Remaining: 2},
			[]string{"exists:r0", "exists:r1", "exists:r2", "exists:r3", "exists:r4"}, nil, false},
		{"a gone file is missing: ok -> missing", google, 2, nil, &copyCloud{gone: map[string]bool{"r1": true}},
			docsbot.CopyCheck{Present: 1, Missing: 1, Total: 2},
			[]string{"exists:r0", "exists:r1"}, map[int]docsbot.SyncStatus{0: docsbot.SyncOK, 1: docsbot.SyncMissing}, false},
		{"429 or network failure is unknown, not missing, and stops the page", google, 3, nil, &copyCloud{errs: map[string]error{"r0": netErr}},
			docsbot.CopyCheck{Unknown: 1, Stop: docsbot.CopyCheckUnavailable, Total: 3, Remaining: 3},
			[]string{"exists:r0"}, map[int]docsbot.SyncStatus{0: docsbot.SyncOK}, false},
		{"a second press after a 429 stops at that copy again without asking, not present", google, 3, nil, &copyCloud{errs: map[string]error{"r0": netErr}},
			docsbot.CopyCheck{Unknown: 1, Stop: docsbot.CopyCheckUnavailable, Total: 3, Remaining: 3},
			[]string{"exists:r0"}, map[int]docsbot.SyncStatus{0: docsbot.SyncOK}, true},
		{"a check timeout is unknown, not missing", google, 1, nil, &copyCloud{errs: map[string]error{"r0": context.DeadlineExceeded}},
			docsbot.CopyCheck{Unknown: 1, Stop: docsbot.CopyCheckUnavailable, Total: 1, Remaining: 1},
			[]string{"exists:r0"}, map[int]docsbot.SyncStatus{0: docsbot.SyncOK}, false},
		{"revoked access stops the page", google, 3, nil, &copyCloud{errs: map[string]error{"r1": docsbot.ErrStorageRevoked}},
			docsbot.CopyCheck{Present: 1, Unknown: 1, Stop: docsbot.CopyCheckRevoked, Total: 3, Remaining: 1},
			[]string{"exists:r0", "exists:r1"}, map[int]docsbot.SyncStatus{1: docsbot.SyncOK}, false},
		{"a changed connection stops the page", google, 3, nil, &copyCloud{errs: map[string]error{"r0": docsbot.ErrBindingChanged}},
			docsbot.CopyCheck{Unknown: 1, Stop: docsbot.CopyCheckChanged, Total: 3, Remaining: 2},
			[]string{"exists:r0"}, nil, false},
		{"uncertain identity goes to manual recovery, not missing", google, 2, nil, &copyCloud{errs: map[string]error{"r0": docsbot.ErrStorageManual}},
			docsbot.CopyCheck{Present: 1, Unknown: 1, Total: 2},
			[]string{"exists:r0", "exists:r1"}, map[int]docsbot.SyncStatus{0: docsbot.SyncFailed}, false},
		{"too large, failed and pending copies are never listed", google, 4, func(i int, d *docsbot.Document) {
			switch i {
			case 1:
				d.BackupStatus, d.RemoteID, d.BackupProvider = docsbot.BackupTooLarge, "", ""
			case 2:
				d.BackupStatus, d.RemoteID, d.BackupProvider = docsbot.BackupFailed, "", ""
			case 3:
				d.Status = docsbot.StatusPending
			}
		}, &copyCloud{}, docsbot.CopyCheck{Present: 1, Total: 1}, []string{"exists:r0"}, nil, false},
		{"a sync in flight is not checked", google, 1, func(_ int, d *docsbot.Document) { d.SyncStatus = docsbot.SyncPending }, &copyCloud{},
			docsbot.CopyCheck{Skipped: 1, Total: 1}, nil, map[int]docsbot.SyncStatus{0: docsbot.SyncPending}, false},
		{"a Yandex copy of an unknown account is never checked or changed", yandex, 2, unverified, &copyCloud{gone: map[string]bool{"r0": true}},
			docsbot.CopyCheck{Skipped: 2, Total: 2}, nil, map[int]docsbot.SyncStatus{0: docsbot.SyncOK, 1: docsbot.SyncOK}, false},
		{"a second press on a Yandex copy of an unknown account is still skipped, never a past result", yandex, 2, unverified, &copyCloud{gone: map[string]bool{"r0": true}},
			docsbot.CopyCheck{Skipped: 2, Total: 2}, nil, map[int]docsbot.SyncStatus{0: docsbot.SyncOK, 1: docsbot.SyncOK}, true},
		{"separate Yandex copies are never checked, so there is nothing to check", yandex, 2, func(_ int, d *docsbot.Document) {
			d.BackupStatus, d.BackupReason = docsbot.BackupFailed, docsbot.BackupReasonIndependent
		}, &copyCloud{}, docsbot.CopyCheck{}, nil, nil, false},
		{"a Yandex copy of the account is checked", yandex, 1, nil, &copyCloud{gone: map[string]bool{"r0": true}},
			docsbot.CopyCheck{Missing: 1, Total: 1}, []string{"exists:r0"}, map[int]docsbot.SyncStatus{0: docsbot.SyncMissing}, false},
		{"a Google copy of an unknown account is proven by its owner, as on the card", google, 1, unverified, &copyCloud{},
			docsbot.CopyCheck{Present: 1, Total: 1}, []string{"owner:r0"}, nil, false},
		{"a Google copy proven to be another account's is counted apart", google, 1, unverified, &copyCloud{owner: accountB},
			docsbot.CopyCheck{OtherAccount: 1, Total: 1}, []string{"owner:r0"}, nil, false},
		{"unknown owner still allows the next copy on repeat", google, 2, unverified, &copyCloud{gone: map[string]bool{"r0": true}},
			docsbot.CopyCheck{Unknown: 1, Present: 1, Recent: 1, Total: 2}, []string{"owner:r0", "owner:r1"}, nil, true},
		{"a Google copy not found by its owner is unknown: it may be another account's", google, 1, unverified, &copyCloud{gone: map[string]bool{"r0": true}},
			docsbot.CopyCheck{Unknown: 1, Total: 1}, []string{"owner:r0"}, map[int]docsbot.SyncStatus{0: docsbot.SyncOK}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newCheckEnv(t, tt.provider, tt.cloud)
			docs := e.seed(tt.n, tt.mod)
			if tt.again {
				_, err := e.svc.CheckCopies(t.Context(), user, docsbot.CopyCursor{})
				require.NoError(t, err)
			}

			res, err := e.svc.CheckCopies(t.Context(), user, docsbot.CopyCursor{})

			require.NoError(t, err)
			require.Equal(t, tt.wantCalls, e.cloud.Calls(), "one cloud call per copy, at most a page")
			require.Equal(t, tt.want.Stop, res.Stop)
			require.Equal(t, [6]int{tt.want.Present, tt.want.Missing, tt.want.Unknown, tt.want.OtherAccount, tt.want.Skipped, tt.want.Recent},
				[6]int{res.Present, res.Missing, res.Unknown, res.OtherAccount, res.Skipped, res.Recent}, "present, missing, unknown, other account, skipped, recent")
			require.Equal(t, tt.want.Total, res.Total)
			require.Equal(t, tt.want.Remaining, res.Remaining)
			require.Len(t, res.MissingDocs, res.Missing)
			require.Equal(t, e.now.In(time.FixedZone("UTC+5", 5*60*60)).Format("15:04"), res.CheckedAt.Format("15:04"), "the time is in the service zone")
			for i, want := range tt.wantSync {
				require.Equal(t, want, e.repo.Docs[docs[i].ID].SyncStatus, "row %d", i)
			}
		})
	}
}

func TestService_CheckCopies_googleOwnerIsRecorded(t *testing.T) {
	e := newCheckEnv(t, docsbot.ProviderGoogle, &copyCloud{})
	doc := e.seed(1, unverified)[0]

	_, err := e.svc.CheckCopies(t.Context(), user, docsbot.CopyCursor{})

	require.NoError(t, err)
	require.Equal(t, docsbottest.AccountA, e.repo.Docs[doc.ID].BackupAccount, "proved like OpenCard does")
}

// A copy on Yandex Disk keeps the name it was uploaded under, and the bot did not give
// all of them the extension it gives now. Such a copy is in its place all the same.
func TestService_CheckCopies_yandexCopyUnderItsFormerName(t *testing.T) {
	const docx = "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
	tests := []struct {
		name, title, mime, file string
		want                    docsbot.SyncStatus
		lookups                 int
	}{
		{"the name of today", "Договор", docx, "Договор.docx", docsbot.SyncOK, 1},
		{"no extension", "Договор", docx, "Договор", docsbot.SyncOK, 2},
		{"a part of the title taken for an extension", "Акт v1.2a", "application/pdf", "Акт v1.pdf", docsbot.SyncOK, 2},
		{"a rare spelling replaced", "Скан.jfif", "image/jpeg", "Скан.jpg", docsbot.SyncOK, 2},
		{"another name", "Договор", docx, "Договор.doc", docsbot.SyncFailed, 2},
		{"another name of a type that has kept its extension", "Договор", "application/pdf", "Акт.pdf", docsbot.SyncFailed, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newCheckEnv(t, docsbot.ProviderYandex, &copyCloud{names: map[string]string{"r0": tt.file}})
			doc := e.seed(1, func(_ int, d *docsbot.Document) { d.Title, d.MIME, d.Kind = tt.title, tt.mime, docsbot.KindDocument })[0]

			card, err := e.svc.OpenCard(t.Context(), user, doc.ID)

			require.NoError(t, err)
			require.Equal(t, tt.want, card.Doc.SyncStatus)
			require.Equal(t, tt.want, e.repo.Docs[doc.ID].SyncStatus)
			require.Len(t, e.cloud.Calls(), tt.lookups)
		})
	}
}

func TestService_CheckCopies_continuesFromTheCursor(t *testing.T) {
	e := newCheckEnv(t, docsbot.ProviderGoogle, &copyCloud{})
	docs := e.seed(7, nil)

	first, err := e.svc.CheckCopies(t.Context(), user, docsbot.CopyCursor{})
	require.NoError(t, err)
	require.Equal(t, docsbot.ExportCursor{CreatedAt: docs[4].CreatedAt, ID: docs[4].ID}, first.Next.ExportCursor)
	require.Equal(t, 2, first.NextPage())

	second, err := e.svc.CheckCopies(t.Context(), user, first.Next)
	require.NoError(t, err)
	require.Equal(t, 2, second.Present)
	require.Zero(t, second.Remaining)
	require.Equal(t, 7, second.Total)
	require.Len(t, e.cloud.Calls(), 7, "no copy is checked twice")
}

func TestService_CheckCopies_stopsAfterReconnect(t *testing.T) {
	e := newCheckEnv(t, docsbot.ProviderGoogle, &copyCloud{})
	e.seed(7, nil)
	first, err := e.svc.CheckCopies(t.Context(), user, docsbot.CopyCursor{})
	require.NoError(t, err)
	e.repo.Generation++
	next, err := e.svc.CheckCopies(t.Context(), user, first.Next)
	require.NoError(t, err)
	require.Equal(t, docsbot.CopyCheckChanged, next.Stop)
	require.Len(t, e.cloud.Calls(), 5)
}

func TestService_CheckCopies_deletedDocumentIsPassedOver(t *testing.T) {
	cloud := &copyCloud{}
	e := newCheckEnv(t, docsbot.ProviderGoogle, cloud)
	docs := e.seed(3, nil)
	cloud.onCall = func(_ context.Context, n int) {
		if n == 1 {
			require.NoError(t, e.repo.DeleteDocument(context.Background(), user, docs[1].ID))
		}
	}

	res, err := e.svc.CheckCopies(t.Context(), user, docsbot.CopyCursor{})

	require.NoError(t, err)
	require.Equal(t, 2, res.Present)
	require.Equal(t, 2, res.Checked())
	require.Equal(t, []string{"exists:r0", "exists:r2"}, cloud.Calls())
	require.Zero(t, res.Remaining)
}

// A stop or the end of the time budget leaves the copy being checked
// unchecked: it is not counted, its row is not changed, and continuing
// starts with it.
func TestService_CheckCopies_interrupted(t *testing.T) {
	tests := []struct {
		name string
		ctx  func(t *testing.T) (context.Context, func(ctx context.Context))
	}{
		{"the user stops it", func(t *testing.T) (context.Context, func(context.Context)) {
			ctx, cancel := context.WithCancel(t.Context())
			return ctx, func(context.Context) { cancel() }
		}},
		{"the time runs out", func(t *testing.T) (context.Context, func(context.Context)) {
			ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
			t.Cleanup(cancel)
			return ctx, func(ctx context.Context) { <-ctx.Done() }
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cloud := &copyCloud{gone: map[string]bool{"r1": true}}
			e := newCheckEnv(t, docsbot.ProviderGoogle, cloud)
			docs := e.seed(4, nil)
			ctx, during := tt.ctx(t)
			cloud.onCall = func(ctx context.Context, n int) {
				if n == 2 {
					during(ctx)
				}
			}

			res, err := e.svc.CheckCopies(ctx, user, docsbot.CopyCursor{})

			require.NoError(t, err)
			require.Equal(t, docsbot.CopyCheckInterrupted, res.Stop)
			require.Equal(t, 1, res.Present)
			require.Zero(t, res.Missing, "an interrupted lookup is not an answer")
			require.Equal(t, docsbot.SyncOK, e.repo.Docs[docs[1].ID].SyncStatus)
			require.Equal(t, docsbot.ExportCursor{CreatedAt: docs[0].CreatedAt, ID: docs[0].ID}, res.Next.ExportCursor)
			require.Equal(t, 3, res.Remaining)

			cloud.onCall = nil
			e.now = e.now.Add(time.Minute)
			next, err := e.svc.CheckCopies(t.Context(), user, res.Next)
			require.NoError(t, err)
			require.Equal(t, 1, next.Missing, "continuing starts with the copy left unchecked")
			require.Equal(t, docs[1].ID, next.MissingDocs[0].ID)
		})
	}
}

// A copy checked less than a minute ago is not looked up again: the check
// reports the last lookup's verdict and says so. After the window it is
// checked again, so a copy that came back is present again.
func TestService_CheckCopies_missingThenBack(t *testing.T) {
	cloud := &copyCloud{gone: map[string]bool{"r0": true}}
	e := newCheckEnv(t, docsbot.ProviderGoogle, cloud)
	doc := e.seed(1, nil)[0]
	check := func() docsbot.CopyCheck {
		t.Helper()
		res, err := e.svc.CheckCopies(t.Context(), user, docsbot.CopyCursor{})
		require.NoError(t, err)
		return res
	}

	require.Equal(t, 1, check().Missing)
	require.Equal(t, docsbot.SyncMissing, e.repo.Docs[doc.ID].SyncStatus)

	cloud.gone = nil
	recent := check()
	require.Equal(t, [2]int{1, 1}, [2]int{recent.Missing, recent.Recent}, "the last lookup's verdict, not looked up")
	require.Len(t, cloud.Calls(), 1)

	e.now = e.now.Add(time.Minute)
	back := check()
	require.Equal(t, [2]int{1, 0}, [2]int{back.Present, back.Recent})
	require.Equal(t, docsbot.SyncOK, e.repo.Docs[doc.ID].SyncStatus, "missing -> ok")
}

// The card and the explicit check share one throttle: a card opened just now
// makes the check report that card's result.
func TestService_CheckCopies_sharesTheCardThrottle(t *testing.T) {
	e := newCheckEnv(t, docsbot.ProviderGoogle, &copyCloud{})
	doc := e.seed(1, nil)[0]
	_, err := e.svc.OpenCard(t.Context(), user, doc.ID)
	require.NoError(t, err)

	res, err := e.svc.CheckCopies(t.Context(), user, docsbot.CopyCursor{})

	require.NoError(t, err)
	require.Equal(t, [2]int{1, 1}, [2]int{res.Present, res.Recent})
	require.Len(t, e.cloud.Calls(), 1, "only the card's lookup")
}

func TestService_CheckCopies_withoutActiveCloud(t *testing.T) {
	cloud := &copyCloud{}
	e := newCheckEnv(t, docsbot.ProviderGoogle, cloud)
	e.seed(2, nil)
	cloud.IsConnected = false

	res, err := e.svc.CheckCopies(t.Context(), user, docsbot.CopyCursor{})

	require.NoError(t, err)
	require.Equal(t, docsbot.CopyCheckNotConnected, res.Stop)
	require.Empty(t, cloud.Calls())
}

// The list changes between pages: a copy deleted after the cursor leaves the
// remainder, one added later (newer than the cursor) joins it.
func TestService_CheckCopies_listChangedBetweenPages(t *testing.T) {
	e := newCheckEnv(t, docsbot.ProviderGoogle, &copyCloud{})
	docs := e.seed(7, nil)
	first, err := e.svc.CheckCopies(t.Context(), user, docsbot.CopyCursor{})
	require.NoError(t, err)

	require.NoError(t, e.repo.DeleteDocument(t.Context(), user, docs[6].ID))
	e.repo.Seed(docsbot.Document{
		UserID: user, Status: docsbot.StatusSaved, Category: docsbot.CatOther, Title: "новый",
		BackupStatus: docsbot.BackupBackedUp, BackupProvider: docsbot.ProviderGoogle, RemoteID: "rNew", SyncStatus: docsbot.SyncOK,
	})
	second, err := e.svc.CheckCopies(t.Context(), user, first.Next)

	require.NoError(t, err)
	require.Equal(t, 2, second.Present)
	require.Zero(t, second.Remaining)
	require.Equal(t, 7, second.Total, "6 left + 1 new")
}

// A lookup that never got an answer must not be reported from its row on the
// very next press: stopping, a timeout or a 429 leaves the copy unchecked, so
// «Проверить ещё» within the throttle window has to look it up, not report
// the old status as a fresh result.
func TestService_CheckCopies_unansweredCopyIsLookedUpAgainAtOnce(t *testing.T) {
	cloud := &copyCloud{gone: map[string]bool{"r1": true}}
	e := newCheckEnv(t, docsbot.ProviderGoogle, cloud)
	docs := e.seed(3, nil)
	ctx, cancel := context.WithCancel(t.Context())
	cloud.onCall = func(_ context.Context, n int) {
		if n == 2 {
			cancel()
		}
	}
	res, err := e.svc.CheckCopies(ctx, user, docsbot.CopyCursor{})
	require.NoError(t, err)
	require.Equal(t, docsbot.CopyCheckInterrupted, res.Stop)

	cloud.onCall = nil
	next, err := e.svc.CheckCopies(t.Context(), user, res.Next) // no clock move

	require.NoError(t, err)
	require.Zero(t, next.Recent, "the interrupted copy was never answered")
	require.Equal(t, 1, next.Missing)
	require.Equal(t, docs[1].ID, next.MissingDocs[0].ID)
}

// A cloud slower than the per-copy timeout gave no answer, but the caller did
// not stop the check: the copy stays throttled, so the cloud is not asked again;
// without an answer to repeat it is unknown, not a past result, and the page
// stops before it as for a cloud that does not answer.
func TestService_CheckCopies_slowCloudStaysThrottled(t *testing.T) {
	cloud := &copyCloud{errs: map[string]error{"r0": context.DeadlineExceeded}}
	e := newCheckEnv(t, docsbot.ProviderGoogle, cloud)
	e.seed(1, nil)
	res, err := e.svc.CheckCopies(t.Context(), user, docsbot.CopyCursor{})
	require.NoError(t, err)
	require.Equal(t, 1, res.Unknown)

	cloud.errs = nil
	next, err := e.svc.CheckCopies(t.Context(), user, docsbot.CopyCursor{}) // no clock move

	require.NoError(t, err)
	require.Equal(t, [3]int{1, 0, 0}, [3]int{next.Unknown, next.Recent, next.Present}, "unknown, recent, present")
	require.Equal(t, docsbot.CopyCheckUnavailable, next.Stop)
	require.True(t, next.Next.IsZero(), "checking again starts with that copy")
	require.Len(t, cloud.Calls(), 1, "not looked up again within the minute")
}

// The throttle tracks at most MaxDocumentsPerUser lookups. A copy it has no
// room for is unknown, without a lookup, and the page goes on: that is the
// bot's limit, not the cloud failing to answer.
func TestService_CheckCopies_fullThrottleIsUnknown(t *testing.T) {
	e := newCheckEnv(t, docsbot.ProviderGoogle, &copyCloud{})
	docs := e.seed(docsbot.MaxDocumentsPerUser+1, nil)
	for _, d := range docs[1:] {
		_, err := e.svc.OpenCard(t.Context(), user, d.ID)
		require.NoError(t, err)
		require.NoError(t, e.repo.DeleteDocument(t.Context(), user, d.ID)) // the check lists only docs[0]
	}
	calls := len(e.cloud.Calls())

	res, err := e.svc.CheckCopies(t.Context(), user, docsbot.CopyCursor{})

	require.NoError(t, err)
	require.Equal(t, [3]int{1, 0, 0}, [3]int{res.Unknown, res.Recent, res.Present}, "unknown, recent, present")
	require.Equal(t, docsbot.CopyCheckDone, res.Stop)
	require.Len(t, e.cloud.Calls(), calls, "no lookup")
}
