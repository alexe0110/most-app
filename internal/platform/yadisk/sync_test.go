package yadisk

import (
	"context"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/oauth"
)

const srcPath = "app:/Входящие/scan.pdf"

func toPassport(docID string) Placement {
	return Placement{FolderName: "Паспорт", Name: "new.pdf", DocID: docID}
}

func TestPlace(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		setup    func(d *fakeDisk)
		from     string
		to       Placement
		want     string
		wantErr  error
		wantMove int
	}{
		{
			name:     "moved (201) returns the new path",
			setup:    func(d *fakeDisk) { d.addFile(srcPath, pdf, "doc-1") },
			from:     srcPath,
			to:       toPassport("doc-1"),
			want:     "app:/Паспорт/new.pdf",
			wantMove: 1,
		},
		{
			name: "taken name (409) gets (n)",
			setup: func(d *fakeDisk) {
				d.addFile(srcPath, pdf, "doc-1")
				d.addFile("app:/Паспорт/new.pdf", pdf, "doc-2")
				d.addFile("app:/Паспорт/new (1).pdf", pdf, "doc-3")
			},
			from:     srcPath,
			to:       toPassport("doc-1"),
			want:     "app:/Паспорт/new (2).pdf",
			wantMove: 3,
		},
		{
			name:     "already in place",
			setup:    func(d *fakeDisk) { d.addFile("app:/Паспорт/new.pdf", pdf, "doc-1") },
			from:     "app:/Паспорт/new.pdf",
			to:       toPassport("doc-1"),
			want:     "app:/Паспорт/new.pdf",
			wantMove: 0,
		},
		{
			name:     "already in place but gone",
			from:     "app:/Паспорт/new.pdf",
			to:       toPassport("doc-1"),
			wantErr:  ErrFileNotFound,
			wantMove: 0,
		},
		{
			name: "already under (n) while the name is taken stays",
			setup: func(d *fakeDisk) {
				d.addFile("app:/Паспорт/new.pdf", pdf, "doc-2")
				d.addFile("app:/Паспорт/new (1).pdf", pdf, "doc-1")
			},
			from:     "app:/Паспорт/new (1).pdf",
			to:       toPassport("doc-1"),
			want:     "app:/Паспорт/new (1).pdf",
			wantMove: 1,
		},
		{
			name: "source gone, target marked with the document is taken",
			setup: func(d *fakeDisk) {
				d.addFile("app:/Паспорт/new.pdf", pdf, "doc-2")
				d.addFile("app:/Паспорт/new (1).pdf", pdf, "doc-1")
			},
			from:     srcPath,
			to:       toPassport("doc-1"),
			want:     "app:/Паспорт/new (1).pdf",
			wantMove: 2,
		},
		{
			name:     "source gone, target marked for another document",
			setup:    func(d *fakeDisk) { d.addFile("app:/Паспорт/new.pdf", pdf, "doc-2") },
			from:     srcPath,
			to:       toPassport("doc-1"),
			wantErr:  ErrFileNotFound,
			wantMove: 2,
		},
		{
			name:     "source gone, no DocID",
			setup:    func(d *fakeDisk) { d.addFile("app:/Паспорт/new.pdf", pdf, "doc-1") },
			from:     srcPath,
			to:       toPassport(""),
			wantErr:  ErrFileNotFound,
			wantMove: 2,
		},
		{
			name:     "source gone, nothing at the target",
			from:     srcPath,
			to:       toPassport("doc-1"),
			wantErr:  ErrFileNotFound,
			wantMove: 2,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			d := newFakeDisk(t)
			if tt.setup != nil {
				tt.setup(d)
			}

			got, err := d.svc().Place(context.Background(), "u1", tt.from, tt.to)

			require.Equal(t, tt.wantMove, d.count("POST /v1/disk/resources/move"))
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tt.want, got)
			require.NotNil(t, d.file(tt.want))
		})
	}
}

// The target folder vanished before the move: it is recreated and the move
// tried once more.
func TestPlace_folderGoneBeforeMove(t *testing.T) {
	t.Parallel()
	d := newFakeDisk(t)
	d.addFile(srcPath, pdf, "doc-1")
	d.once["POST /v1/disk/resources/move"] = http.StatusNotFound

	got, err := d.svc().Place(context.Background(), "u1", srcPath, toPassport("doc-1"))

	require.NoError(t, err)
	require.Equal(t, "app:/Паспорт/new.pdf", got)
	require.Equal(t, 2, d.count("PUT /v1/disk/resources"))
	moves := d.callsTo("POST /v1/disk/resources/move")
	require.Len(t, moves, 2)
	require.Equal(t, []string{srcPath}, moves[1].query["from"])
	require.Equal(t, []string{"false"}, moves[1].query["overwrite"])
	require.Empty(t, moves[1].query["force_async"])
}

func TestTrash(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		exists  bool
		wantErr error
	}{
		{"204 moves to trash", true, nil},
		{"404 is file not found", false, ErrFileNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			d := newFakeDisk(t)
			if tt.exists {
				d.addFile(srcPath, pdf, "doc-1")
			}

			err := d.svc().Trash(context.Background(), "u1", srcPath)

			require.ErrorIs(t, err, tt.wantErr)
			calls := d.callsTo("DELETE /v1/disk/resources")
			require.Len(t, calls, 1)
			require.Equal(t, srcPath, calls[0].diskPath)
			require.Empty(t, calls[0].query["permanently"], "never a hard delete")
			require.Nil(t, d.file(srcPath))
		})
	}
}

func TestExists(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		exists  bool
		fail    int
		want    bool
		wantErr bool
	}{
		{name: "200 is there", exists: true, want: true},
		{name: "404 is gone", exists: false, want: false},
		{name: "500 is an error, not gone", exists: true, fail: http.StatusInternalServerError, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			d := newFakeDisk(t)
			if tt.exists {
				d.addFile(srcPath, pdf, "doc-1")
			}
			if tt.fail != 0 {
				d.fail["GET /v1/disk/resources"] = tt.fail
			}

			got, err := d.svc().Exists(context.Background(), "u1", srcPath)

			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tt.want, got)
		})
	}
}

func TestReplace(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		exists  bool
		docID   string
		put202  bool
		wantErr error
		plain   bool
	}{
		{name: "overwrites and marks again", exists: true, docID: "doc-1"},
		{name: "unmarked file stays unmarked", exists: true},
		{name: "404 is file not found", exists: false, wantErr: ErrFileNotFound},
		{name: "202 not on the disk yet is a plain error", exists: true, docID: "doc-1", put202: true, plain: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			d := newFakeDisk(t)
			if tt.exists {
				d.addFile(srcPath, []byte("old"), tt.docID)
			}
			d.put202 = tt.put202

			err := d.svc().Replace(context.Background(), "u1", srcPath, "application/pdf", pdf)

			switch {
			case tt.wantErr != nil:
				require.ErrorIs(t, err, tt.wantErr)
				return
			case tt.plain:
				require.ErrorContains(t, err, "not on the disk yet")
				require.NotErrorIs(t, err, ErrFileNotFound)
				return
			}
			require.NoError(t, err)
			f := d.file(srcPath)
			require.Equal(t, pdf, f.data)
			if tt.docID != "" {
				require.Equal(t, tt.docID, f.props[docIDProperty], "mark written again after overwrite")
			} else {
				require.Empty(t, f.props)
			}
			links := d.callsTo("GET /v1/disk/resources/upload")
			require.Len(t, links, 1)
			require.Equal(t, []string{"true"}, links[0].query["overwrite"])
			require.Equal(t, srcPath, links[0].diskPath)
		})
	}
}

type syncOp struct {
	name string
	call func(s *Service) error
}

func syncOps() []syncOp {
	ctx := context.Background()
	return []syncOp{
		{"place", func(s *Service) error {
			_, err := s.Place(ctx, "u1", srcPath, toPassport("doc-1"))
			return err
		}},
		{"trash", func(s *Service) error { return s.Trash(ctx, "u1", srcPath) }},
		{"exists", func(s *Service) error {
			_, err := s.Exists(ctx, "u1", srcPath)
			return err
		}},
		{"replace", func(s *Service) error { return s.Replace(ctx, "u1", srcPath, "application/pdf", pdf) }},
	}
}

// Every sync operation maps statuses the same way: 401 is revoked, 403 outside
// a write is a plain error (not storage full), throttling and outages are plain.
func TestSyncOps_statusMapping(t *testing.T) {
	t.Parallel()
	tests := []struct {
		status  int
		wantErr error
	}{
		{http.StatusUnauthorized, ErrAccessRevoked},
		{http.StatusForbidden, nil},
		{http.StatusLocked, nil},
		{http.StatusTooManyRequests, nil},
		{http.StatusInternalServerError, nil},
	}
	for _, op := range syncOps() {
		for _, tt := range tests {
			t.Run(op.name+"/"+http.StatusText(tt.status), func(t *testing.T) {
				t.Parallel()
				d := newFakeDisk(t)
				d.addFile(srcPath, pdf, "doc-1")
				for _, k := range []string{"GET /v1/disk/resources", "DELETE /v1/disk/resources", "POST /v1/disk/resources/move"} {
					d.fail[k] = tt.status
				}

				err := op.call(d.svc())

				require.Error(t, err)
				if tt.wantErr != nil {
					require.ErrorIs(t, err, tt.wantErr)
					return
				}
				for _, e := range []error{ErrStorageFull, ErrAccessRevoked, ErrFileNotFound} {
					require.NotErrorIs(t, err, e)
				}
			})
		}
	}
}

func TestSyncOps_tokenErrors(t *testing.T) {
	t.Parallel()
	tests := []struct {
		in, want error
	}{
		{oauth.ErrAccessRevoked, ErrAccessRevoked},
		{oauth.ErrAccessDisconnected, ErrAccessDisconnected},
	}
	for _, op := range syncOps() {
		for _, tt := range tests {
			t.Run(op.name+"/"+tt.want.Error(), func(t *testing.T) {
				t.Parallel()
				d := newFakeDisk(t)
				s := New(fakeTokens{err: tt.in}, WithBaseURL(d.url))

				require.ErrorIs(t, op.call(s), tt.want)
				require.Empty(t, d.calls)
			})
		}
	}
}
