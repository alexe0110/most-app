package yadisk

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

func sampleUpload() Upload {
	return Upload{FolderName: "Паспорт и ID", Name: "scan.pdf", MIME: "application/pdf", Data: []byte("bytes"), DocID: "d1"}
}

func uploadForTest(ctx context.Context, s *Service, up Upload) (File, error) {
	prepared, err := s.PrepareUpload(ctx, "u", up)
	if err != nil || prepared.Href == "" {
		return prepared.File, err
	}
	err = s.PutIndependent(ctx, "u", prepared, up)
	return prepared.File, err
}

func TestUpload(t *testing.T) {
	for _, tt := range []struct {
		name  string
		setup func(d *fakeDisk, up Upload)
		want  error
		puts  int
	}{
		{"absent creates an independent copy", func(*fakeDisk, Upload) {}, ErrIndependentCopy, 1},
		{"unique matching marked file is recovered", func(d *fakeDisk, up Upload) {
			d.addFile(filePath(up.FolderName, up.Name), up.Data, up.DocID)
		}, nil, 0},
		{"same bytes without a mark get a different filename", func(d *fakeDisk, up Upload) {
			d.addFile(filePath(up.FolderName, up.Name), up.Data, "")
		}, ErrIndependentCopy, 1},
		{"another mark never authorizes adoption", func(d *fakeDisk, up Upload) {
			d.addFile(filePath(up.FolderName, up.Name), up.Data, "d2")
		}, ErrIndependentCopy, 1},
		{"changed bytes under the expected mark conflict", func(d *fakeDisk, up Upload) {
			d.addFile(filePath(up.FolderName, up.Name), []byte("different"), up.DocID)
		}, errConflicting, 0},
		{"duplicate marks are ambiguous", func(d *fakeDisk, up Upload) {
			d.addFile(filePath(up.FolderName, up.Name), up.Data, up.DocID)
			d.addFile(filePath(up.FolderName, nameVariant(up.Name, 1)), up.Data, up.DocID)
		}, errAmbiguous, 0},
		{"same mark outside the expected namespace cannot be recovered", func(d *fakeDisk, up Upload) {
			d.addFile(filePath("Другое", up.Name), up.Data, up.DocID)
		}, ErrIndependentCopy, 1},
		{"occupied attempt locator is never overwritten", func(d *fakeDisk, up Upload) {
			d.addFile(IndependentPath(up.DocID), up.Data, "")
		}, errUnverified, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			d, up := newFakeDisk(t), sampleUpload()
			tt.setup(d, up)
			file, err := uploadForTest(t.Context(), d.svc(), up)

			require.ErrorIs(t, err, tt.want)
			switch {
			case err == nil:
				require.Equal(t, filePath(up.FolderName, up.Name), file.ID)
			case errors.Is(err, ErrIndependentCopy):
				require.Contains(t, []string{filePath(up.FolderName, up.Name), filePath(up.FolderName, nameVariant(up.Name, 1))}, file.ID)
				require.Equal(t, up.Data, d.file(file.ID).data)
			default:
				require.Empty(t, file.ID)
			}
			require.Equal(t, tt.puts, d.count("PUT /href"))
			requireNoMutations(t, d)
			for _, c := range d.callsTo("GET /v1/disk/resources/upload") {
				require.Equal(t, []string{"false"}, c.query["overwrite"])
				require.Contains(t, []string{filePath(up.FolderName, up.Name), filePath(up.FolderName, nameVariant(up.Name, 1))}, c.diskPath)
				require.Equal(t, "OAuth "+testToken, c.auth)
			}
			for _, c := range d.callsTo("PUT /href") {
				require.Empty(t, c.auth, "no OAuth token is sent to the signed URL")
			}
		})
	}
}

func TestUpload_preservesExistingFileOnNameConflict(t *testing.T) {
	d, up := newFakeDisk(t), sampleUpload()
	original := []byte("user-created")
	originalPath := filePath(up.FolderName, up.Name)
	d.addFile(originalPath, original, "")

	got, err := uploadForTest(t.Context(), d.svc(), up)

	require.ErrorIs(t, err, ErrIndependentCopy)
	require.Equal(t, filePath(up.FolderName, "scan (1).pdf"), got.ID)
	require.Equal(t, original, d.file(originalPath).data)
	require.Equal(t, up.Data, d.file(got.ID).data)
	require.Equal(t, 1, d.count("PUT /href"))
	for _, call := range d.callsTo("GET /v1/disk/resources/upload") {
		require.Equal(t, []string{"false"}, call.query["overwrite"])
	}
	requireNoMutations(t, d)
}

func TestUpload_verifiesUniquenessAcrossPages(t *testing.T) {
	d, up := newFakeDisk(t), sampleUpload()
	d.addFile(filePath(up.FolderName, "a.pdf"), up.Data, up.DocID)
	for n := range listLimit - 1 {
		d.addFile(filePath(up.FolderName, fmt.Sprintf("b%03d.pdf", n)), []byte("other"), "other")
	}
	d.addFile(filePath(up.FolderName, "z.pdf"), up.Data, up.DocID)

	got, err := uploadForTest(t.Context(), d.svc(), up)

	require.ErrorIs(t, err, errAmbiguous)
	require.Empty(t, got.ID)
	require.Equal(t, 2, d.count("GET /v1/disk/resources"))
	require.Zero(t, d.count("PUT /href"))
	requireNoMutations(t, d)
}

func TestUpload_readFailuresAndCancellation(t *testing.T) {
	t.Run("transient status before any write", func(t *testing.T) {
		d := newFakeDisk(t)
		d.fail["GET /v1/disk/resources"] = http.StatusServiceUnavailable
		_, err := uploadForTest(t.Context(), d.svc(), sampleUpload())
		require.ErrorContains(t, err, "503")
		require.NotErrorIs(t, err, ErrManual)
		require.Zero(t, d.count("PUT /href"))
	})
	t.Run("canceled before any write", func(t *testing.T) {
		d := newFakeDisk(t)
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		_, err := uploadForTest(ctx, d.svc(), sampleUpload())
		require.ErrorIs(t, err, context.Canceled)
		require.Zero(t, d.count("PUT /href"))
	})
	t.Run("malformed successful metadata", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			require.Equal(t, http.MethodGet, r.Method)
			_, _ = w.Write([]byte(`{"type":"dir"}`))
		}))
		defer server.Close()
		_, err := uploadForTest(t.Context(), New(fakeTokens{}, WithBaseURL(server.URL)), sampleUpload())
		require.ErrorIs(t, err, ErrManual)
	})
}

// Nothing has been sent before the link is there, so a refusal on the way to it
// is an ordinary failure whatever its status.
func TestPrepareUpload_refusalIsRetryable(t *testing.T) {
	const list, folder, link = "GET /v1/disk/resources", "PUT /v1/disk/resources", "GET /v1/disk/resources/upload"
	statuses := []int{http.StatusBadRequest, http.StatusNotFound, http.StatusLocked, http.StatusTooManyRequests, http.StatusServiceUnavailable}
	for _, step := range []string{list, folder, link} {
		for _, status := range statuses {
			if step == list && status == http.StatusNotFound {
				continue // an absent folder holds no previous copy
			}
			t.Run(fmt.Sprintf("%s %d", step, status), func(t *testing.T) {
				d := newFakeDisk(t)
				d.fail[step] = status

				prepared, err := d.svc().PrepareUpload(t.Context(), "u", sampleUpload())

				require.Error(t, err)
				require.NotErrorIs(t, err, ErrManual)
				require.NotErrorIs(t, err, ErrStorageFull)
				require.Empty(t, prepared.Href)
				require.Zero(t, d.count("PUT /href"))
			})
		}
	}
}

func TestPrepareUpload_exhaustsConfirmedConflictsWithoutWriting(t *testing.T) {
	d, up := newFakeDisk(t), sampleUpload()
	for n := range maxNameTries {
		d.addFile(filePath(up.FolderName, nameVariant(up.Name, n)), []byte("user file"), "")
	}
	_, err := d.svc().PrepareUpload(t.Context(), "u", up)
	require.ErrorIs(t, err, errConflict)
	require.NotErrorIs(t, err, ErrManual)
	calls := d.callsTo("GET /v1/disk/resources/upload")
	require.Len(t, calls, maxNameTries)
	for n, c := range calls {
		require.Equal(t, filePath(up.FolderName, nameVariant(up.Name, n)), c.diskPath)
		require.Equal(t, []string{"false"}, c.query["overwrite"])
	}
	require.Zero(t, d.count("PUT /href"))
	requireNoMutations(t, d)
}

func TestPrepareUpload_invalidLinkIsDefiniteFailure(t *testing.T) {
	d := newFakeDisk(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/disk/resources/upload" {
			_, _ = w.Write([]byte(`{"href":"/invalid"}`))
			return
		}
		d.ServeHTTP(w, r)
	}))
	defer server.Close()
	_, err := New(fakeTokens{}, WithBaseURL(server.URL)).PrepareUpload(t.Context(), "u", sampleUpload())
	require.ErrorContains(t, err, "invalid upload link")
	require.NotErrorIs(t, err, ErrManual)
	require.Zero(t, d.count("PUT /href"))
}
