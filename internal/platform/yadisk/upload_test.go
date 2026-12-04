package yadisk

import (
	"context"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

var pdf = []byte("pdf-bytes")

func testUpload() Upload {
	return Upload{FolderName: "Паспорт", Name: "scan.pdf", MIME: "application/pdf", Data: pdf, DocID: "doc-1"}
}

func fillFolder(d *fakeDisk, n int) {
	for i := range n {
		d.addFile(fmt.Sprintf("app:/Паспорт/a%03d.pdf", i), []byte("other"), "")
	}
}

func TestUpload(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		setup   func(d *fakeDisk)
		up      func(u *Upload)
		want    string
		wantPut int
	}{
		{
			name:    "new folder and file",
			want:    "app:/Паспорт/scan.pdf",
			wantPut: 1,
		},
		{
			name:    "existing folder (409)",
			setup:   func(d *fakeDisk) { d.folders["app:/Паспорт/"] = true },
			want:    "app:/Паспорт/scan.pdf",
			wantPut: 1,
		},
		{
			name:    "taken name gets (1)",
			setup:   func(d *fakeDisk) { d.addFile("app:/Паспорт/scan.pdf", []byte("other"), "doc-2") },
			want:    "app:/Паспорт/scan (1).pdf",
			wantPut: 1,
		},
		{
			name:    "own marked file is reused",
			setup:   func(d *fakeDisk) { d.addFile("app:/Паспорт/old.pdf", []byte("older"), "doc-1") },
			want:    "app:/Паспорт/old.pdf",
			wantPut: 0,
		},
		{
			name:    "unmarked file with same content is marked and reused",
			setup:   func(d *fakeDisk) { d.addFile("app:/Паспорт/scan.pdf", pdf, "") },
			want:    "app:/Паспорт/scan.pdf",
			wantPut: 0,
		},
		{
			name:    "file marked for another document is never taken",
			setup:   func(d *fakeDisk) { d.addFile("app:/Паспорт/scan.pdf", pdf, "doc-2") },
			want:    "app:/Паспорт/scan (1).pdf",
			wantPut: 1,
		},
		{
			name:    "unmarked file with other content is not taken",
			setup:   func(d *fakeDisk) { d.addFile("app:/Паспорт/scan.pdf", []byte("other"), "") },
			want:    "app:/Паспорт/scan (1).pdf",
			wantPut: 1,
		},
		{
			name: "own mark wins over an earlier unmarked match",
			setup: func(d *fakeDisk) {
				d.addFile("app:/Паспорт/a.pdf", pdf, "")
				d.addFile("app:/Паспорт/b.pdf", pdf, "doc-1")
			},
			want:    "app:/Паспорт/b.pdf",
			wantPut: 0,
		},
		{
			name:    "reserved URL characters in folder and file name",
			up:      func(u *Upload) { u.FolderName, u.Name = "Фото & сканы #1+", "a&b #c+d=e%20 ж.pdf" },
			want:    "app:/Фото & сканы #1+/a&b #c+d=e%20 ж.pdf",
			wantPut: 1,
		},
		{
			name:    "exactly one full page without the document",
			setup:   func(d *fakeDisk) { fillFolder(d, listLimit) },
			want:    "app:/Паспорт/scan.pdf",
			wantPut: 1,
		},
		{
			name:    "no DocID skips the lookup",
			setup:   func(d *fakeDisk) { d.addFile("app:/Паспорт/scan.pdf", pdf, "") },
			up:      func(u *Upload) { u.DocID = "" },
			want:    "app:/Паспорт/scan (1).pdf",
			wantPut: 1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			d := newFakeDisk(t)
			if tt.setup != nil {
				tt.setup(d)
			}
			up := testUpload()
			if tt.up != nil {
				tt.up(&up)
			}

			f, err := d.svc().Upload(context.Background(), "u1", up)

			require.NoError(t, err)
			require.Equal(t, tt.want, f.ID)
			require.Equal(t, tt.wantPut, d.count("PUT /href"))
			got := d.file(tt.want)
			require.NotNil(t, got)
			if up.DocID != "" {
				require.Equal(t, up.DocID, got.props[docIDProperty])
			}
		})
	}
}

// The upload href is pre-signed: the token must not travel to it.
func TestUpload_putWithoutAuthorization(t *testing.T) {
	t.Parallel()
	d := newFakeDisk(t)

	_, err := d.svc().Upload(context.Background(), "u1", testUpload())

	require.NoError(t, err)
	puts := d.callsTo("PUT /href")
	require.Len(t, puts, 1)
	require.Empty(t, puts[0].auth)
	links := d.callsTo("GET /v1/disk/resources/upload")
	require.Len(t, links, 1)
	require.Equal(t, "OAuth "+testToken, links[0].auth)
	require.Equal(t, []string{"false"}, links[0].query["overwrite"])
}

// A 202 on PUT may leave the file off the disk for a while: the mark or the
// check then gets 404, which must be a plain retryable error, never "missing"
// and never success. The retry finds the landed file by content.
func TestUpload_accepted202NotYetOnDisk(t *testing.T) {
	t.Parallel()
	d := newFakeDisk(t)
	d.put202 = true
	s := d.svc()

	_, err := s.Upload(context.Background(), "u1", testUpload())

	require.Error(t, err)
	require.NotErrorIs(t, err, ErrFileNotFound)
	require.NotErrorIs(t, err, errNotFound)

	d.land()
	f, err := s.Upload(context.Background(), "u1", testUpload())

	require.NoError(t, err)
	require.Equal(t, "app:/Паспорт/scan.pdf", f.ID)
	require.Equal(t, 1, d.count("PUT /href"))
	require.Equal(t, "doc-1", d.file(f.ID).props[docIDProperty])
}

// Without a DocID nothing marks the file, so the check after a 202 is what
// reports it is not there yet.
func TestUpload_accepted202VerifyFails(t *testing.T) {
	t.Parallel()
	d := newFakeDisk(t)
	d.put202 = true
	up := testUpload()
	up.DocID = ""

	_, err := d.svc().Upload(context.Background(), "u1", up)

	require.ErrorContains(t, err, "not on the disk yet")
	require.NotErrorIs(t, err, ErrFileNotFound)
}

// The folder scan pages through the listing: the document's file sits on the
// second page.
func TestUpload_findsMarkOnSecondPage(t *testing.T) {
	t.Parallel()
	d := newFakeDisk(t)
	fillFolder(d, listLimit+20)
	d.addFile("app:/Паспорт/z.pdf", []byte("older"), "doc-1")

	f, err := d.svc().Upload(context.Background(), "u1", testUpload())

	require.NoError(t, err)
	require.Equal(t, "app:/Паспорт/z.pdf", f.ID)
	require.Zero(t, d.count("GET /v1/disk/resources/upload"))
	lists := d.callsTo("GET /v1/disk/resources")
	require.Len(t, lists, 2)
	require.Equal(t, []string{"0"}, lists[0].query["offset"])
	require.Equal(t, []string{"100"}, lists[1].query["offset"])
}

// The scan stops on the last page: an empty folder and a folder of exactly one
// full page each cost one listing request, 101 items cost two.
func TestUpload_listingStopsOnLastPage(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		items int
		lists int
	}{
		{"empty folder", 0, 1},
		{"exactly one full page", listLimit, 1},
		{"one item over a page", listLimit + 1, 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			d := newFakeDisk(t)
			fillFolder(d, tt.items)

			_, err := d.svc().Upload(context.Background(), "u1", testUpload())

			require.NoError(t, err)
			require.Equal(t, tt.lists, d.count("GET /v1/disk/resources")-1, "minus the final check of the upload")
		})
	}
}

// A 404 while listing (the folder vanished after it was created) is a plain
// error for the queue, not a missing file.
func TestUpload_listing404IsPlain(t *testing.T) {
	t.Parallel()
	d := newFakeDisk(t)
	d.fail["GET /v1/disk/resources"] = http.StatusNotFound

	_, err := d.svc().Upload(context.Background(), "u1", testUpload())

	require.Error(t, err)
	require.NotErrorIs(t, err, ErrFileNotFound)
	require.Zero(t, d.count("PUT /href"))
}

// The folder vanished between creating it and asking for the upload link:
// it is recreated once; a second 404 is a plain error, not a missing file.
func TestUpload_folderGoneBeforeLink(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		once    bool
		wantErr bool
	}{
		{"recreated and uploaded", true, false},
		{"still gone", false, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			d := newFakeDisk(t)
			if tt.once {
				d.once["GET /v1/disk/resources/upload"] = http.StatusNotFound
			} else {
				d.fail["GET /v1/disk/resources/upload"] = http.StatusNotFound
			}

			f, err := d.svc().Upload(context.Background(), "u1", testUpload())

			require.Equal(t, 2, d.count("PUT /v1/disk/resources"), "folder recreated once")
			require.Equal(t, 2, d.count("GET /v1/disk/resources/upload"))
			if tt.wantErr {
				require.Error(t, err)
				require.NotErrorIs(t, err, ErrFileNotFound)
				return
			}
			require.NoError(t, err)
			require.Equal(t, "app:/Паспорт/scan.pdf", f.ID)
		})
	}
}

func TestUpload_errors(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		key     string
		status  int
		wantErr error
	}{
		{"403 on link is storage full", "GET /v1/disk/resources/upload", http.StatusForbidden, ErrStorageFull},
		{"507 on link is storage full", "GET /v1/disk/resources/upload", http.StatusInsufficientStorage, ErrStorageFull},
		{"403 on PUT is storage full", "PUT /href", http.StatusForbidden, ErrStorageFull},
		{"507 on PUT is storage full", "PUT /href", http.StatusInsufficientStorage, ErrStorageFull},
		{"401 on list is revoked", "GET /v1/disk/resources", http.StatusUnauthorized, ErrAccessRevoked},
		{"413 on PUT is plain", "PUT /href", http.StatusRequestEntityTooLarge, nil},
		{"423 on PUT is plain", "PUT /href", http.StatusLocked, nil},
		{"429 on link is plain", "GET /v1/disk/resources/upload", http.StatusTooManyRequests, nil},
		{"500 on mark is plain", "PATCH /v1/disk/resources", http.StatusInternalServerError, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			d := newFakeDisk(t)
			d.fail[tt.key] = tt.status

			_, err := d.svc().Upload(context.Background(), "u1", testUpload())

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

func TestVerify(t *testing.T) {
	t.Parallel()
	d := newFakeDisk(t)
	d.addFile("app:/Паспорт/scan.pdf", pdf, "")
	good := content{md5: md5hex(pdf), size: int64(len(pdf))}
	tests := []struct {
		name    string
		path    string
		want    content
		wantErr string
	}{
		{"same content", "app:/Паспорт/scan.pdf", good, ""},
		{"other md5", "app:/Паспорт/scan.pdf", content{md5: "x", size: good.size}, "content mismatch"},
		{"other size", "app:/Паспорт/scan.pdf", content{md5: good.md5, size: 1}, "content mismatch"},
		{"not there yet", "app:/Паспорт/none.pdf", good, "not on the disk yet"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := d.svc().verify(context.Background(), testToken, tt.path, tt.want)

			if tt.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, tt.wantErr)
			require.NotErrorIs(t, err, ErrFileNotFound)
		})
	}
}
