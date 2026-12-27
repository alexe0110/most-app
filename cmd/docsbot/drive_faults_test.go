package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"path"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/docsbottest"
	"github.com/alexe0110/most-app/internal/platform/gdrive"
)

const driveFolder = "application/vnd.google-apps.folder"

type driveFile struct {
	ID            string            `json:"id"`
	Name          string            `json:"name"`
	MIME          string            `json:"mimeType"`
	Parents       []string          `json:"parents"`
	Trashed       bool              `json:"trashed"`
	OwnedByMe     bool              `json:"ownedByMe"`
	AppProperties map[string]string `json:"appProperties"`
	created       time.Time
}

// memoryDrive is the part of Google Drive the bot uses. A new file, not a folder,
// is listed only once it is listedAfter old.
type memoryDrive struct {
	files       []*driveFile
	listedAfter time.Duration
}

var (
	driveByName   = regexp.MustCompile(`name='([^']*)'`)
	driveByParent = regexp.MustCompile(`'([^']*)' in parents`)
	driveByDoc    = regexp.MustCompile(`value='([^']*)'`)
)

func (d *memoryDrive) search(q string) []*driveFile {
	found := []*driveFile{}
	for _, f := range d.files {
		name, parent, doc := driveByName.FindStringSubmatch(q), driveByParent.FindStringSubmatch(q), driveByDoc.FindStringSubmatch(q)
		if f.Trashed || f.MIME != driveFolder && time.Since(f.created) < d.listedAfter || name != nil && f.Name != name[1] || parent != nil && !slices.Contains(f.Parents, parent[1]) ||
			doc != nil && f.AppProperties["most_doc_id"] != doc[1] || strings.Contains(q, driveFolder) && f.MIME != driveFolder {
			continue
		}
		found = append(found, f)
	}
	return found
}

func (d *memoryDrive) add(f driveFile) *driveFile {
	f.ID, f.OwnedByMe, f.created = fmt.Sprintf("id-%d", len(d.files)+1), true, time.Now()
	d.files = append(d.files, &f)
	return &f
}

// count returns the folders or the files that are not in the trash.
func (d *memoryDrive) count(folders bool) int {
	n := 0
	for _, f := range d.files {
		if !f.Trashed && (f.MIME == driveFolder) == folders {
			n++
		}
	}
	return n
}

func (d *memoryDrive) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	id := path.Base(r.URL.Path)
	i := slices.IndexFunc(d.files, func(f *driveFile) bool { return f.ID == id })
	var answer any
	switch {
	case r.Method == http.MethodGet && id == "files":
		answer = map[string]any{"files": d.search(r.URL.Query().Get("q"))}
	case r.Method == http.MethodPost:
		body := io.Reader(r.Body)
		if _, params, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); params["boundary"] != "" {
			body, _ = multipart.NewReader(r.Body, params["boundary"]).NextPart() // the metadata goes first
		}
		var f driveFile
		_ = json.NewDecoder(body).Decode(&f)
		answer = d.add(f)
	case i < 0:
		w.WriteHeader(http.StatusNotFound)
		return
	case r.Method == http.MethodPatch:
		_ = json.NewDecoder(r.Body).Decode(d.files[i])
		if to := r.URL.Query().Get("addParents"); to != "" {
			d.files[i].Parents = []string{to}
		}
		fallthrough
	default:
		answer = d.files[i]
	}
	_ = json.NewEncoder(w).Encode(answer)
}

type driveClient struct{ transport http.RoundTripper }

func (c driveClient) Client(context.Context, string) (*http.Client, error) {
	return &http.Client{Transport: c.transport}, nil
}

// memoryFolders is the bot's folder cache.
type memoryFolders struct {
	ids     map[string]string
	pending map[string]time.Time
}

func (c memoryFolders) FolderID(_ context.Context, _, _, key string) (string, bool, error) {
	id, ok := c.ids[key]
	return id, ok, nil
}

func (c memoryFolders) SaveFolderID(_ context.Context, _, _, key, id string) error {
	c.ids[key] = id
	return nil
}

func (c memoryFolders) DeleteFolderID(_ context.Context, _, _, key string) error {
	delete(c.ids, key)
	return nil
}

func (c memoryFolders) FolderPending(_ context.Context, _, key string) (time.Duration, bool, error) {
	at, ok := c.pending[key]
	return time.Since(at), ok, nil
}

func (c memoryFolders) ReserveFolder(_ context.Context, _, _, key string) error {
	c.pending[key] = time.Now()
	return nil
}

func (c memoryFolders) ClearFolderPending(_ context.Context, _, _, key string) error {
	delete(c.pending, key)
	return nil
}

type noLock struct{}

func (noLock) Acquire(ctx context.Context, _ string) (context.Context, func(), error) {
	return ctx, func() {}, nil
}

func newMemoryDrive(tr *spoiledCloud) gdriveStorage {
	cache := memoryFolders{ids: map[string]string{}, pending: map[string]time.Time{}}
	return gdriveStorage{gd: gdrive.New(driveClient{tr}, cache, gdrive.WithFolderLocker(noLock{}))}
}

// Whatever call of a job Drive answers badly, and whether or not it was carried
// out, there is one file at the end, in its place, and no second folder.
func TestGoogleDrive_faultsLeaveOneFile(t *testing.T) {
	is := func(method, prefix string) func(*http.Request) bool {
		return func(r *http.Request) bool { return r.Method == method && strings.HasPrefix(r.URL.Path, prefix) }
	}
	calls := []struct {
		name  string
		match func(*http.Request) bool
		write bool
	}{
		{"read", is(http.MethodGet, "/drive/v3/files"), false},
		{"create folder", is(http.MethodPost, "/drive/v3/files"), true},
		{"create file", is(http.MethodPost, "/upload/drive/v3/files"), true},
		{"place", is(http.MethodPatch, "/drive/v3/files/"), true},
	}
	for _, call := range calls {
		for _, fault := range []answerFault{fault429, fault503, faultTimeout, faultBroken} {
			for _, landed := range []bool{false, true} {
				if landed && (!call.write || fault.refuses()) {
					continue
				}
				for _, times := range []int{1, always} {
					name := fmt.Sprintf("%s/%s/landed=%t/times=%d", call.name, fault.name, landed, times)
					reason := docsbot.BackupReasonUnavailable // of an upload that gives up
					if call.name == "create file" && !fault.refuses() {
						reason = docsbot.BackupReasonUncertain
					}
					t.Run(name, func(t *testing.T) {
						synctest.Test(t, func(t *testing.T) {
							testDriveFault(t, &spoiledCloud{match: call.match, fault: fault, landed: landed, times: times}, reason)
						})
					})
				}
			}
		}
	}
}

func testDriveFault(t *testing.T, tr *spoiledCloud, gaveUp docsbot.BackupReason) {
	drive := &memoryDrive{}
	tr.cloud = drive
	broken := tr.times == always && !tr.landed // it can never work
	e := newFaultEnv(docsbot.ProviderGoogle, newMemoryDrive(tr), nil)
	mend := func() { tr.times = 0 }

	e.upload(t)
	if e.doc().BackupStatus != docsbot.BackupBackedUp {
		require.True(t, broken)
		require.Equal(t, docsbot.BackupFailed, e.doc().BackupStatus)
		require.Equal(t, gaveUp, e.doc().BackupReason)
		require.True(t, e.doc().UploadRetryable(docsbot.ProviderGoogle))
		require.Zero(t, drive.count(false))
		mend()
		require.NoError(t, e.svc.RetryBackup(t.Context(), docsbottest.TestUserID, e.id, docsbot.CardMessage{}))
		time.Sleep(time.Minute) // the user reads the notice first
		e.upload(t)
	}
	require.Equal(t, docsbot.BackupBackedUp, e.doc().BackupStatus)
	require.Equal(t, 1, drive.count(false))
	remote := e.doc().RemoteID

	_, err := e.svc.Rename(t.Context(), docsbottest.TestUserID, e.id, "renamed")
	require.NoError(t, err)
	_, err = e.svc.Recategorize(t.Context(), docsbottest.TestUserID, e.id, docsbot.CatWork)
	require.NoError(t, err)
	e.sync(t)
	if e.doc().SyncStatus != docsbot.SyncOK {
		require.True(t, broken)
		require.True(t, e.doc().SyncRetryable())
		mend()
		require.NoError(t, e.svc.RetrySync(t.Context(), docsbottest.TestUserID, e.id))
		time.Sleep(time.Minute)
		e.sync(t)
	}
	require.Equal(t, docsbot.SyncOK, e.doc().SyncStatus)
	require.Equal(t, remote, e.doc().RemoteID)
	require.Equal(t, 1, drive.count(false))
	require.Equal(t, 3, drive.count(true), "the root and two categories")
	file := drive.files[slices.IndexFunc(drive.files, func(f *driveFile) bool { return f.ID == remote })]
	folder := drive.files[slices.IndexFunc(drive.files, func(f *driveFile) bool { return f.Name == docsbot.CatWork.FolderName() })]
	require.Equal(t, "renamed.pdf", file.Name)
	require.Equal(t, []string{folder.ID}, file.Parents)
}

// A file of a deleted document ends in the trash however Drive answers, or the
// job gives up and the worker says the file is kept.
func TestGoogleDrive_trashFaults(t *testing.T) {
	isTrash := func(r *http.Request) bool { return r.Method == http.MethodPatch }
	for _, fault := range []answerFault{fault429, fault503, faultTimeout, faultBroken} {
		for _, landed := range []bool{false, true} {
			if landed && fault.refuses() {
				continue
			}
			for _, times := range []int{1, always} {
				t.Run(fmt.Sprintf("%s/landed=%t/times=%d", fault.name, landed, times), func(t *testing.T) {
					synctest.Test(t, func(t *testing.T) {
						drive := &memoryDrive{}
						file := drive.add(driveFile{Name: "scan.pdf"})
						tr := &spoiledCloud{cloud: drive, match: isTrash, fault: fault, landed: landed, times: times}
						e := newFaultEnv(docsbot.ProviderGoogle, newMemoryDrive(tr), nil)
						ref := docsbot.RemoteRef{DocID: "deleted", RemoteID: file.ID, Account: docsbottest.AccountA}

						err := attempts(func() error {
							return e.svc.TrashRemote(t.Context(), docsbottest.TestUserID, docsbot.ProviderGoogle, ref)
						})

						if times == always && !landed {
							require.Error(t, err)
							require.False(t, file.Trashed)
							return
						}
						require.NoError(t, err)
						require.True(t, file.Trashed)
					})
				})
			}
		}
	}
}

// A document left without a known result, by a worker that died in the middle or
// by a job that gave up, takes its own file from Drive.
func TestGoogleDrive_unknownResultIsSettledByRetry(t *testing.T) {
	states := []struct {
		name   string
		status docsbot.BackupStatus
		reason docsbot.BackupReason
	}{
		{"uploading", docsbot.BackupUploading, ""},
		{"failed uncertain", docsbot.BackupFailed, docsbot.BackupReasonUncertain},
	}
	for _, state := range states {
		for _, landed := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s/landed=%t", state.name, landed), func(t *testing.T) {
				drive := &memoryDrive{}
				e := newFaultEnv(docsbot.ProviderGoogle, newMemoryDrive(&spoiledCloud{cloud: drive}), func(d *docsbot.Document) {
					d.BackupStatus, d.BackupReason = state.status, state.reason
				})
				if landed {
					drive.add(driveFile{Name: "scan.pdf", AppProperties: map[string]string{"most_doc_id": string(e.id)}})
				}

				if state.status == docsbot.BackupFailed {
					require.NoError(t, e.svc.RetryBackup(t.Context(), docsbottest.TestUserID, e.id, docsbot.CardMessage{}))
				}
				e.upload(t)

				require.Equal(t, docsbot.BackupBackedUp, e.doc().BackupStatus)
				require.Equal(t, 1, drive.count(false))
			})
		}
	}
}

// Drive may list a new file late. Until then a repeat, by the queue or by the
// user, must not take «not listed» for «not there» and send a second one.
func TestGoogleDrive_lateListingLeavesOneFile(t *testing.T) {
	sends := func(r *http.Request) bool { return strings.HasPrefix(r.URL.Path, "/upload/") }
	all := func(*http.Request) bool { return true }
	ends := []struct {
		name string
		next *answerFault // how Drive answers everything after the first send, nil for well
	}{
		{"settled by the job", nil},
		{"access lost, repeated at once", &fault401},
		{"outage until the last attempt, repeated at once", &fault503},
	}
	for _, listedAfter := range []time.Duration{5 * time.Second, 115 * time.Second} {
		for _, fault := range []answerFault{fault503, faultTimeout, faultBroken} {
			for _, end := range ends {
				t.Run(fmt.Sprintf("%s/%s/%s", listedAfter, fault.name, end.name), func(t *testing.T) {
					synctest.Test(t, func(t *testing.T) {
						drive := &memoryDrive{listedAfter: listedAfter}
						tr := &spoiledCloud{cloud: drive, match: sends, fault: fault, landed: true, times: 1}
						e := newFaultEnv(docsbot.ProviderGoogle, newMemoryDrive(tr), nil)
						_, err := e.svc.Backup(t.Context(), docsbottest.TestUserID, e.id)
						require.ErrorIs(t, err, docsbot.ErrUploadUnclear)

						if end.next != nil {
							tr.match, tr.fault, tr.landed, tr.times = all, *end.next, false, always
							e.upload(t)
							require.Equal(t, docsbot.BackupFailed, e.doc().BackupStatus)
							require.Equal(t, docsbot.BackupReasonUncertain, e.doc().BackupReason, "the file is not forgotten")
							tr.times = 0
							require.NoError(t, e.svc.RetryBackup(t.Context(), docsbottest.TestUserID, e.id, docsbot.CardMessage{}))
						}
						e.upload(t)

						require.Equal(t, docsbot.BackupBackedUp, e.doc().BackupStatus)
						require.Equal(t, 1, drive.count(false))
					})
				})
			}
		}
	}
}

// While a folder creation is unconfirmed, another document of the category makes
// no second folder, and goes through once the reservation is over.
func TestGoogleDrive_unconfirmedFolderHoldsTheNextDocument(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		drive := &memoryDrive{}
		tr := &spoiledCloud{
			cloud: drive, fault: faultBroken, times: 1,
			match: func(r *http.Request) bool { return r.Method == http.MethodPost && r.URL.Path == "/drive/v3/files" },
		}
		e := newFaultEnv(docsbot.ProviderGoogle, newMemoryDrive(tr), nil)
		second := e.doc()
		second.ID, second.TgFileID = "", "tg-2"
		next := e
		next.id = e.repo.Seed(second).ID
		backup := func(id docsbot.DocumentID) error {
			_, err := e.svc.Backup(t.Context(), docsbottest.TestUserID, id)
			return err
		}

		require.Error(t, backup(e.id))
		require.Error(t, backup(next.id))
		require.Zero(t, drive.count(true), "nothing is created while the first creation may be on its way")

		time.Sleep(3 * time.Minute)
		require.NoError(t, backup(next.id))
		require.NoError(t, backup(e.id))

		require.Equal(t, 2, drive.count(true), "the root and one category")
		require.Equal(t, 2, drive.count(false))
	})
}

// Between a lost answer to a move and its repeat the user and the connection may
// change: the newest title and category win, and a connection that is not the
// copy's gets no write.
func TestGoogleDrive_changesBetweenSyncAttempts(t *testing.T) {
	tests := []struct {
		name     string
		change   func(*testing.T, faultEnv, *driveFile)
		want     docsbot.SyncStatus
		wantName string
	}{
		{"edited again", func(t *testing.T, e faultEnv, _ *driveFile) {
			_, err := e.svc.Rename(t.Context(), docsbottest.TestUserID, e.id, "newest")
			require.NoError(t, err)
			_, err = e.svc.Recategorize(t.Context(), docsbottest.TestUserID, e.id, docsbot.CatRealty)
			require.NoError(t, err)
		}, docsbot.SyncOK, "newest.pdf"},
		{"the user trashed the file", func(_ *testing.T, _ faultEnv, f *driveFile) { f.Trashed = true }, docsbot.SyncMissing, "first.pdf"},
		{"another account", func(_ *testing.T, e faultEnv, _ *driveFile) { e.repo.Account = "account-b" }, docsbot.SyncFailed, "first.pdf"},
		{"disconnected", func(_ *testing.T, e faultEnv, _ *driveFile) { e.repo.Chosen = "" }, docsbot.SyncFailed, "first.pdf"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				drive := &memoryDrive{}
				tr := &spoiledCloud{cloud: drive, match: func(*http.Request) bool { return false }}
				e := newFaultEnv(docsbot.ProviderGoogle, newMemoryDrive(tr), nil)
				e.upload(t)
				file := drive.files[slices.IndexFunc(drive.files, func(f *driveFile) bool { return f.ID == e.doc().RemoteID })]
				_, err := e.svc.Rename(t.Context(), docsbottest.TestUserID, e.id, "first")
				require.NoError(t, err)
				tr.match = func(r *http.Request) bool { return r.Method == http.MethodPatch }
				tr.fault, tr.landed, tr.times = faultBroken, true, 1
				_, err = e.svc.SyncRemote(t.Context(), docsbottest.TestUserID, e.id)
				require.Error(t, err)
				tt.change(t, e, file)
				writes := 0
				tr.match = func(r *http.Request) bool {
					if r.Method != http.MethodGet {
						writes++
					}
					return false
				}

				e.sync(t)

				require.Equal(t, tt.want, e.doc().SyncStatus)
				require.Equal(t, tt.wantName, file.Name)
				require.Equal(t, 1, len(drive.search(`value='`+string(e.id)+`'`))+trashedCount(drive))
				if tt.want == docsbot.SyncOK {
					folder := drive.search(`name='` + docsbot.CatRealty.FolderName() + `'`)
					require.Len(t, folder, 1)
					require.Equal(t, []string{folder[0].ID}, file.Parents)
				} else {
					require.Zero(t, writes)
				}
			})
		})
	}
}

func trashedCount(d *memoryDrive) int {
	n := 0
	for _, f := range d.files {
		if f.Trashed {
			n++
		}
	}
	return n
}

// An upload whose answer was lost, followed by an outage until the last attempt,
// leaves a file that may be in Drive: deleting the document must say so.
func TestGoogleDrive_deletingAfterGivingUpWarnsOfAPossibleFile(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		drive := &memoryDrive{}
		tr := &spoiledCloud{
			cloud: drive, fault: faultBroken, landed: true, times: 1,
			match: func(r *http.Request) bool { return strings.HasPrefix(r.URL.Path, "/upload/") },
		}
		e := newFaultEnv(docsbot.ProviderGoogle, newMemoryDrive(tr), nil)
		_, err := e.svc.Backup(t.Context(), docsbottest.TestUserID, e.id)
		require.Error(t, err)
		tr.match, tr.fault, tr.landed, tr.times = func(*http.Request) bool { return true }, fault503, false, always
		e.upload(t)
		require.Equal(t, docsbot.BackupFailed, e.doc().BackupStatus)
		require.Equal(t, 1, drive.count(false))

		deleted, err := e.svc.Delete(t.Context(), docsbottest.TestUserID, e.id)

		require.NoError(t, err)
		require.True(t, deleted.RemoteKept, "the file is in Drive and nothing will remove it")
	})
}
