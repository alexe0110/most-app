package gdrive

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// readPatch records a files.update and applies a move and rename to the stored file.
func (d *fakeDrive) readPatch(r *http.Request) {
	body, err := io.ReadAll(r.Body)
	require.NoError(d.t, err)
	d.patches = append(d.patches, patchCall{path: r.URL.Path, query: r.URL.RawQuery, body: string(body)})
	var m struct {
		Name string `json:"name"`
	}
	require.NoError(d.t, json.Unmarshal(body, &m))
	id := strings.TrimPrefix(r.URL.Path, "/drive/v3/files/")
	for i, f := range d.stored {
		if f.id == id {
			d.stored[i].name = m.Name
			if to := r.URL.Query().Get("addParents"); to != "" {
				d.stored[i].parent = to
			}
		}
	}
}

func TestUpload_idempotentByDocID(t *testing.T) {
	t.Parallel()
	d := &fakeDrive{}
	svc := newService(t, d, fakeClients{}, newFakeCache())
	up := testUpload()
	up.DocID = "doc-1"

	first, err := svc.Upload(context.Background(), "user-1", up)
	require.NoError(t, err)
	require.True(t, d.hasAppProps)
	require.Equal(t, "doc-1", d.stored[0].docID)

	second, err := svc.Upload(context.Background(), "user-1", up)
	require.NoError(t, err)
	require.Equal(t, first.ID, second.ID)
	require.Equal(t, 1, d.uploads)
	require.Contains(t, d.lastFileQ, "trashed=false")
	require.Contains(t, d.lastFileQ, "value='doc-1'")
}

// An empty DocID (legacy callers) keeps the plain upload: no appProperties,
// no lookup by property.
func TestUpload_emptyDocIDSkipsIdempotency(t *testing.T) {
	t.Parallel()
	d := &fakeDrive{}
	svc := newService(t, d, fakeClients{}, newFakeCache())

	f, err := svc.Upload(context.Background(), "user-1", testUpload())

	require.NoError(t, err)
	require.Equal(t, "file-1", f.ID)
	require.False(t, d.hasAppProps)
	require.Empty(t, d.lastFileQ, "no appProperties lookup without a DocID")
	require.Equal(t, 1, d.uploads)
}

// Files of other documents are not reused.
func TestUpload_docIDLookupIsScoped(t *testing.T) {
	t.Parallel()
	d := &fakeDrive{}
	svc := newService(t, d, fakeClients{}, newFakeCache())
	a, b := testUpload(), testUpload()
	a.DocID, b.DocID = "doc-a", "doc-b"

	fa, err := svc.Upload(context.Background(), "user-1", a)
	require.NoError(t, err)
	fb, err := svc.Upload(context.Background(), "user-1", b)
	require.NoError(t, err)

	require.NotEqual(t, fa.ID, fb.ID)
	require.Equal(t, 2, d.uploads)
	require.NotContains(t, d.lastFileQ, "in parents", "the lookup spans every folder")
}

// A file uploaded earlier for the document is reused wherever it is: one in
// another category folder (the category changed meanwhile) is moved into the
// category folder instead of being uploaded again.
func TestUpload_docIDFoundFile(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		first       Upload // the earlier upload
		existing    string // a name already taken in the category folder
		extraParent string // a second parent of the earlier file
		trashed     bool   // the earlier file is in the trash
		patch404    int    // files.update calls that answer 404 first
		wantUploads int    // 0 means 1
		wantPatches int
		wantQuery   []string
		wantNoMove  bool // the update renames only
		wantBody    string
	}{
		{name: "in the category folder is returned as is", first: testUpload()},
		{
			name:        "in the category folder under an old name is renamed",
			first:       Upload{Account: testAccount, CacheKey: "passport", FolderName: "Паспорт и ID", Name: "old.pdf", Data: []byte("x")},
			wantPatches: 1, wantNoMove: true,
			wantBody: `{"name":"scan.pdf"}`,
		},
		{
			// The category folder vanished between the alive-check and the move:
			// Upload drops the cache, resolves the folder again and moves once more.
			name:        "vanished folder on move is retried",
			first:       Upload{Account: testAccount, CacheKey: "other", FolderName: "Другое", Name: "old.pdf", Data: []byte("x")},
			patch404:    1,
			wantPatches: 2,
			wantQuery:   []string{"addParents=folder-%D0%9F"},
		},
		{
			name:        "in another folder is moved",
			first:       Upload{Account: testAccount, CacheKey: "other", FolderName: "Другое", Name: "old.pdf", Data: []byte("x")},
			wantPatches: 1,
			wantQuery:   []string{"addParents=folder-%D0%9F%D0%B0%D1%81%D0%BF%D0%BE%D1%80%D1%82+%D0%B8+ID", "removeParents=folder-%D0%94%D1%80%D1%83%D0%B3%D0%BE%D0%B5"},
			wantBody:    `{"name":"scan.pdf"}`,
		},
		{
			name:        "moved under a free name",
			first:       Upload{Account: testAccount, CacheKey: "other", FolderName: "Другое", Name: "old.pdf", Data: []byte("x")},
			existing:    "scan.pdf",
			wantPatches: 1,
			wantBody:    `{"name":"scan (1).pdf"}`,
		},
		{
			name:        "several parents are all replaced",
			first:       Upload{Account: testAccount, CacheKey: "other", FolderName: "Другое", Name: "old.pdf", Data: []byte("x")},
			extraParent: "side",
			wantPatches: 1,
			wantQuery:   []string{"addParents=folder-%D0%9F", "removeParents=folder-%D0%94%D1%80%D1%83%D0%B3%D0%BE%D0%B5%2Cside"},
			wantBody:    `{"name":"scan.pdf"}`,
		},
		{
			name:        "category folder among several parents is kept",
			first:       Upload{Account: testAccount, CacheKey: "other", FolderName: "Другое", Name: "old.pdf", Data: []byte("x")},
			extraParent: "folder-Паспорт и ID",
			wantPatches: 1,
			wantQuery:   []string{"removeParents=folder-%D0%94%D1%80%D1%83%D0%B3%D0%BE%D0%B5"},
			wantBody:    `{"name":"scan.pdf"}`,
		},
		{
			name:        "trashed file is not reused",
			first:       Upload{Account: testAccount, CacheKey: "other", FolderName: "Другое", Name: "old.pdf", Data: []byte("x")},
			trashed:     true,
			wantUploads: 2,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := &fakeDrive{}
			svc := newService(t, d, fakeClients{}, newFakeCache())
			first := tt.first
			first.DocID = "doc-1"
			f1, err := svc.Upload(context.Background(), "user-1", first)
			require.NoError(t, err)
			d.existingName = tt.existing
			if tt.extraParent != "" {
				d.stored[0].extraParents = []string{tt.extraParent}
			}
			d.stored[0].trashed = tt.trashed
			d.patch404 = tt.patch404

			up := testUpload()
			up.DocID = "doc-1"
			f2, err := svc.Upload(context.Background(), "user-1", up)

			require.NoError(t, err)
			if tt.wantUploads > 0 {
				require.NotEqual(t, f1.ID, f2.ID)
				require.Equal(t, tt.wantUploads, d.uploads)
				require.Contains(t, d.lastFileQ, "trashed=false")
				return
			}
			require.Equal(t, f1.ID, f2.ID)
			require.Equal(t, 1, d.uploads, "no new upload")
			require.Len(t, d.patches, tt.wantPatches)
			if tt.wantPatches > 0 {
				last := d.patches[len(d.patches)-1]
				require.JSONEq(t, cmp.Or(tt.wantBody, `{"name":"scan.pdf"}`), last.body)
				for _, q := range tt.wantQuery {
					require.Contains(t, last.query, q)
				}
				if tt.wantNoMove {
					require.NotContains(t, last.query, "Parents")
				}
				if tt.extraParent == "folder-Паспорт и ID" {
					require.NotContains(t, last.query, "removeParents=folder-%D0%9F", "the target stays a parent")
				}
				require.Equal(t, "folder-Паспорт и ID", d.stored[0].parent)
			}
		})
	}
}

// The lookup must not match a quote in the id as query syntax.
func TestUpload_docIDIsEscapedInQuery(t *testing.T) {
	t.Parallel()
	d := &fakeDrive{}
	svc := newService(t, d, fakeClients{}, newFakeCache())
	up := testUpload()
	up.DocID = "x' or trashed=true or name='"

	_, err := svc.Upload(context.Background(), "user-1", up)

	require.NoError(t, err)
	require.Contains(t, d.lastFileQ, `value='x\' or trashed=true or name=\''`)
}

// The file is known to be there once it is found: a folder that then cannot be
// resolved for the second try to move it does not change that.
func TestUpload_foundFileStaysKnownThroughTheFolderRetry(t *testing.T) {
	t.Parallel()
	moved := false
	d := &fakeDrive{stored: []storedFile{{id: "f1", docID: "doc-1", parent: "old-folder", name: "scan.pdf"}}, patch404: 1}
	tr := &faultyTransport{fault: faultUnavailable, times: 1, match: func(r *http.Request) bool {
		retry := moved // the first request after the move
		moved = moved || r.Method == http.MethodPatch
		return retry
	}}
	svc := newFaultyService(t, d, newFakeCache(), tr)
	up := testUpload()
	up.DocID = "doc-1"

	_, err := svc.Upload(t.Context(), "user-1", up)

	require.ErrorIs(t, err, ErrUploadUnclear)
	require.Zero(t, d.uploads)
}

// Whatever became of the first create, a repeat of the document's upload ends
// with one file: it looks for the file before making another.
func TestUpload_repeatAfterLostAnswerKeepsOneFile(t *testing.T) {
	t.Parallel()
	isUpload := func(r *http.Request) bool { return r.URL.Path == "/upload/drive/v3/files" }
	for _, f := range []fault{faultRateLimited, faultUnavailable, faultTimeout, faultBroken, faultNoID, faultCutBody} {
		for _, landed := range []bool{false, true} {
			if landed && f.refused() {
				continue // Drive said it made nothing
			}
			t.Run(fmt.Sprintf("%s, file made %t", f.name, landed), func(t *testing.T) {
				t.Parallel()
				d := &fakeDrive{}
				tr := &faultyTransport{match: isUpload, fault: f, landed: landed, times: 1}
				svc := newFaultyService(t, d, newFakeCache(), tr)
				up := testUpload()
				up.DocID = "doc-1"

				_, err := svc.Upload(t.Context(), "user-1", up)
				require.Error(t, err)
				require.NotErrorIs(t, err, ErrNotOwner, "a repeat may help")
				require.Equal(t, !f.refused(), errors.Is(err, ErrUploadUnclear))

				got, err := svc.Upload(t.Context(), "user-1", up)
				require.NoError(t, err)
				require.Len(t, d.stored, 1)
				require.Equal(t, d.stored[0].id, got.ID)
				wantCreates := 2
				if landed {
					wantCreates = 1
				}
				require.Equal(t, wantCreates, tr.seen)
			})
		}
	}
}

// A lookup that does not say for certain that the document has no file never
// leads to another one.
func TestUpload_unsureLookupCreatesNothing(t *testing.T) {
	t.Parallel()
	mine := storedFile{id: "f1", docID: "doc-1", parent: "old-folder", name: "scan.pdf"}
	foreign, second := mine, mine
	foreign.foreign, second.id = true, "f2"
	tests := []struct {
		name    string
		stored  []storedFile
		partial string
		refused bool // for good, a repeat does not help
	}{
		{name: "file of another owner", stored: []storedFile{foreign}, refused: true},
		{name: "two files of the document", stored: []storedFile{mine, second}, refused: true},
		{name: "incomplete search", partial: "incompleteSearch"},
		{name: "more pages", partial: "nextPageToken"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			d := &fakeDrive{stored: tt.stored, partial: tt.partial}
			svc := newService(t, d, fakeClients{}, newFakeCache())
			up := testUpload()
			up.DocID = "doc-1"

			_, err := svc.Upload(t.Context(), "user-1", up)

			require.Error(t, err)
			require.Equal(t, tt.refused, errors.Is(err, ErrNotOwner))
			require.Equal(t, len(tt.stored) > 0, errors.Is(err, ErrUploadUnclear), "the file is there")
			require.Zero(t, d.uploads)
			require.Empty(t, d.patches)
		})
	}
}
