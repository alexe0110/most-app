package gdrive

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/oauth"
)

type occupiedFolder struct {
	busy error
}

func (l occupiedFolder) Acquire(ctx context.Context, key string) (context.Context, func(), error) {
	if key == "names:google:target" {
		return ctx, nil, l.busy
	}
	return ctx, func() {}, nil
}

func TestPlace_andUploadShareDestinationNameLock(t *testing.T) {
	busy := errors.New("concurrent placement")
	drive := &syncDrive{folderID: "target", name: "old.pdf"}
	svc := newSyncSvc(t, drive, fakeClients{}, WithFolderLocker(occupiedFolder{busy}))
	up := testUpload()
	_, err := svc.Place(t.Context(), "u1", "f1", Placement{Account: testAccount, FolderName: up.FolderName, Name: up.Name})
	require.ErrorIs(t, err, busy)
	_, err = svc.Upload(t.Context(), "u1", up)
	require.ErrorIs(t, err, busy)
	require.Empty(t, drive.patches)
	for _, q := range drive.listQs {
		require.Contains(t, q, folderMIME, "a busy folder prevents even the filename lookup")
	}
}

func TestPlace(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		drive       *syncDrive // folderID defaults to "target"
		to          string     // new name; "new.pdf" when empty
		wantErr     error
		wantPatches int
		wantBody    string
		wantQuery   []string // substrings of the PATCH query
		noMove      bool     // the PATCH carries no parent change
		wantLookup  string   // substring expected in a name lookup
	}{
		{
			name:        "moves and renames in one update",
			drive:       &syncDrive{name: "old.pdf", parents: []string{"old"}},
			wantPatches: 1, wantBody: `{"name":"new.pdf"}`, wantQuery: []string{"addParents=target", "removeParents=old"},
		},
		{
			name:        "all parents are removed",
			drive:       &syncDrive{name: "new.pdf", parents: []string{"a", "b"}},
			wantPatches: 1, wantBody: `{"name":"new.pdf"}`, wantQuery: []string{"addParents=target", "removeParents=a%2Cb"},
		},
		{
			name:        "target among several parents is kept",
			drive:       &syncDrive{name: "new.pdf", parents: []string{"target", "b"}},
			wantPatches: 1, wantBody: `{"name":"new.pdf"}`, wantQuery: []string{"addParents=target", "removeParents=b"},
		},
		{
			name:        "moves with the same name",
			drive:       &syncDrive{name: "new.pdf", parents: []string{"old"}},
			wantPatches: 1, wantBody: `{"name":"new.pdf"}`, wantQuery: []string{"addParents=target", "removeParents=old"},
		},
		{
			name:        "renames in place",
			drive:       &syncDrive{name: "old.pdf", parents: []string{"target"}},
			wantPatches: 1, wantBody: `{"name":"new.pdf"}`, noMove: true,
		},
		{name: "already in place", drive: &syncDrive{name: "new.pdf", parents: []string{"target"}}},
		{
			name:        "name taken in the target folder gets suffix",
			drive:       &syncDrive{name: "old.pdf", parents: []string{"old"}, taken: map[string]string{"target/new.pdf": "other"}},
			wantPatches: 1, wantBody: `{"name":"new (1).pdf"}`, wantQuery: []string{"addParents=target"},
		},
		{
			// "new.pdf" and "new (1).pdf" are taken by other files: pick (2).
			name: "collision chain",
			drive: &syncDrive{name: "old.pdf", parents: []string{"target"}, taken: map[string]string{
				"target/new.pdf": "other1", "target/new (1).pdf": "other2",
			}},
			wantPatches: 1, wantBody: `{"name":"new (2).pdf"}`, noMove: true,
		},
		{
			name:  "own name is not a collision",
			drive: &syncDrive{name: "new.pdf", parents: []string{"target"}, taken: map[string]string{"target/new.pdf": "f1"}},
		},
		{
			// The file already carries "new (1).pdf" because "new.pdf" is another file's:
			// a repeated sync must not rename again.
			name: "already suffixed is idempotent",
			drive: &syncDrive{name: "new (1).pdf", parents: []string{"target"}, taken: map[string]string{
				"target/new.pdf": "other", "target/new (1).pdf": "f1",
			}},
		},
		{
			name:  "collision without extension",
			drive: &syncDrive{name: "old", parents: []string{"target"}, taken: map[string]string{"target/new": "other"}},
			to:    "new", wantPatches: 1, wantBody: `{"name":"new (1)"}`,
		},
		{
			name:  "quote in name does not break query",
			drive: &syncDrive{name: "old.pdf", parents: []string{"target"}},
			to:    `it's.pdf`, wantPatches: 1, wantBody: `{"name":"it's.pdf"}`, wantLookup: `it\'s.pdf`,
		},
		{name: "missing file", drive: &syncDrive{fileStatus: http.StatusNotFound}, wantErr: ErrFileNotFound},
		{name: "trashed file is missing", drive: &syncDrive{name: "old.pdf", parents: []string{"old"}, trashed: true}, wantErr: ErrFileNotFound},
		{name: "revoked", drive: &syncDrive{fileStatus: http.StatusUnauthorized}, wantErr: ErrAccessRevoked},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			to := tt.to
			if to == "" {
				to = "new.pdf"
			}
			if tt.drive.folderID == "" {
				tt.drive.folderID = "target"
			}
			svc := newSyncSvc(t, tt.drive, fakeClients{})
			id, err := svc.Place(context.Background(), "u1", "f1", Placement{Account: testAccount, CacheKey: "passport", FolderName: "Паспорт", Name: to})
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				require.Empty(t, tt.drive.patches)
				return
			}
			require.NoError(t, err)
			require.Equal(t, "f1", id, "Drive keeps the file id")
			require.Len(t, tt.drive.patches, tt.wantPatches)
			if tt.wantPatches > 0 {
				require.JSONEq(t, tt.wantBody, tt.drive.patches[0].body)
				for _, q := range tt.wantQuery {
					require.Contains(t, tt.drive.patches[0].query, q)
				}
				if tt.noMove {
					require.NotContains(t, tt.drive.patches[0].query, "Parents")
				}
			}
			if tt.wantLookup != "" {
				require.Contains(t, tt.drive.listQs, "name='"+tt.wantLookup+"' and 'target' in parents and trashed=false")
			}
		})
	}
}

func TestPlace_rootFolder(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		opts     []Option
		wantRoot string
	}{
		{"default", nil, `name='Most Docs'`},
		{"custom", []Option{WithRootFolder("Most Docs Test")}, `name='Most Docs Test'`},
		{"empty keeps default", []Option{WithRootFolder("")}, `name='Most Docs'`},
		{"apostrophe is escaped", []Option{WithRootFolder("Bob's Docs")}, `name='Bob\'s Docs'`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := &syncDrive{name: "new.pdf", parents: []string{"old"}, folderID: "target"}
			svc := newSyncSvc(t, d, fakeClients{}, tt.opts...)

			_, err := svc.Place(context.Background(), "u1", "f1", Placement{Account: testAccount, CacheKey: "passport", FolderName: "Паспорт", Name: "new.pdf"})
			require.NoError(t, err)

			require.NotEmpty(t, d.listQs)
			require.Contains(t, d.listQs[0], tt.wantRoot, "first lookup is the root folder")
			require.Contains(t, d.listQs[0], "'root' in parents")
			require.Len(t, d.patches, 1)
			require.Contains(t, d.patches[0].query, "addParents=target")
		})
	}
}

func TestPlace_twiceIsIdempotent(t *testing.T) {
	t.Parallel()
	d := &syncDrive{name: "new.pdf", parents: []string{"target"}, folderID: "target"}
	svc := newSyncSvc(t, d, fakeClients{})
	to := Placement{Account: testAccount, CacheKey: "passport", FolderName: "Паспорт", Name: "new.pdf"}
	for range 2 {
		_, err := svc.Place(context.Background(), "u1", "f1", to)
		require.NoError(t, err)
	}
	require.Empty(t, d.patches)
}

func TestPlace_staleCachedFolder(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		drive       *syncDrive // the cache points at "stale"; a fresh lookup finds "fresh"
		wantErr     error
		wantPatches int
	}{
		{
			// Drive no longer has the cached folder: the alive-check drops it.
			name:        "gone at the alive-check",
			drive:       &syncDrive{name: "new.pdf", parents: []string{"old"}, folderID: "fresh", goneFolders: map[string]bool{"stale": true}},
			wantPatches: 1,
		},
		{
			// Alive at the check, gone at the move: the 404 resets the cache and
			// resolve+move runs once more.
			name:        "gone at the move",
			drive:       &syncDrive{name: "new.pdf", parents: []string{"old"}, folderID: "fresh", patch404: 1},
			wantPatches: 2,
		},
		{
			name:        "still 404 after the retry",
			drive:       &syncDrive{name: "new.pdf", parents: []string{"old"}, folderID: "fresh", patch404: 2},
			wantErr:     ErrFileNotFound,
			wantPatches: 2,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cache := newFakeCache()
			cache.ids["passport"] = "stale"
			svc := New(fakeClients{}, cache, WithBaseURL(serve(t, tt.drive)))

			id, err := svc.Place(context.Background(), "u1", "f1", Placement{Account: testAccount, CacheKey: "passport", FolderName: "Паспорт", Name: "new.pdf"})

			require.Contains(t, cache.deleted, "passport")
			require.Len(t, tt.drive.patches, tt.wantPatches)
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			require.Equal(t, "f1", id)
			require.Equal(t, "fresh", cache.ids["passport"])
			require.Contains(t, tt.drive.patches[len(tt.drive.patches)-1].query, "addParents=fresh")
		})
	}
}

func TestPlace_serverErrorAndOAuth(t *testing.T) {
	t.Parallel()
	to := Placement{Account: testAccount, CacheKey: "passport", FolderName: "Паспорт", Name: "x"}
	d := &syncDrive{fileStatus: http.StatusServiceUnavailable}
	_, err := newSyncSvc(t, d, fakeClients{}).Place(context.Background(), "u1", "f1", to)
	require.Error(t, err)
	require.NotErrorIs(t, err, ErrFileNotFound)
	require.NotErrorIs(t, err, ErrAccessRevoked)

	_, err = newSyncSvc(t, &syncDrive{}, fakeClients{err: oauth.ErrAccessRevoked}).Place(context.Background(), "u1", "f1", to)
	require.ErrorIs(t, err, ErrAccessRevoked)
}
