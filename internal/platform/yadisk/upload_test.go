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
		{"same bytes without a mark are unverified", func(d *fakeDisk, up Upload) {
			d.addFile(filePath(up.FolderName, up.Name), up.Data, "")
		}, errUnverified, 0},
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
			file, err := d.svc().Upload(t.Context(), "u", up)

			require.ErrorIs(t, err, tt.want)
			if err == nil {
				require.Equal(t, filePath(up.FolderName, up.Name), file.ID)
			} else {
				require.Empty(t, file.ID)
			}
			require.Equal(t, tt.puts, d.count("PUT /href"))
			requireNoMutations(t, d)
			for _, c := range d.callsTo("GET /v1/disk/resources/upload") {
				require.Equal(t, []string{"false"}, c.query["overwrite"])
				require.Equal(t, IndependentPath(up.DocID), c.diskPath)
				require.Equal(t, "OAuth "+testToken, c.auth)
			}
			for _, c := range d.callsTo("PUT /href") {
				require.Empty(t, c.auth, "no OAuth token is sent to the signed URL")
			}
		})
	}
}

func TestUpload_isNotLinkedOnPartialOutcome(t *testing.T) {
	for _, tt := range []struct {
		name    string
		put202  bool
		putCode int
	}{
		{"asynchronous admission", true, 0},
		{"unexpected successful status", false, http.StatusNoContent},
		{"server error after submitting bytes", false, http.StatusServiceUnavailable},
	} {
		t.Run(tt.name, func(t *testing.T) {
			d, up := newFakeDisk(t), sampleUpload()
			d.put202, d.fail["PUT /href"] = tt.put202, tt.putCode

			got, err := d.svc().Upload(t.Context(), "u", up)
			require.ErrorIs(t, err, ErrManual)
			require.Empty(t, got.ID)
			require.Equal(t, 1, d.count("PUT /href"))
			requireNoMutations(t, d)

			if tt.put202 {
				d.land()
				up.Name, up.FolderName = "renamed.jpg", "Другие документы"
				got, err = d.svc().Upload(t.Context(), "u", up)
				require.ErrorIs(t, err, errUnverified)
				require.Empty(t, got.ID)
				require.Equal(t, 1, d.count("PUT /href"))
				require.Equal(t, up.Data, d.file(IndependentPath(up.DocID)).data)
			}
		})
	}
}

type interruptedUpload struct {
	http.RoundTripper
	cancel context.CancelFunc
}

func (t interruptedUpload) RoundTrip(r *http.Request) (*http.Response, error) {
	resp, err := t.RoundTripper.RoundTrip(r)
	if err != nil || r.URL.Path != "/href" {
		return resp, err
	}
	_ = resp.Body.Close() // Simulate losing the response after Disk received the bytes.
	t.cancel()
	return nil, context.Canceled
}

func TestUpload_cancelAfterBytesReachDisk(t *testing.T) {
	d, up := newFakeDisk(t), sampleUpload()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	client := &http.Client{Transport: interruptedUpload{RoundTripper: http.DefaultTransport, cancel: cancel}, Timeout: defaultTimeout}
	s := New(fakeTokens{}, WithBaseURL(d.url), WithHTTPClient(client))

	file, err := s.Upload(ctx, "u", up)

	require.ErrorIs(t, err, ErrManual)
	require.ErrorIs(t, err, context.Canceled)
	require.Empty(t, file.ID)
	require.Equal(t, up.Data, d.file(IndependentPath(up.DocID)).data)
	require.Equal(t, 1, d.count("PUT /href"))
	requireNoMutations(t, d)
}

func TestUpload_verifiesUniquenessAcrossPages(t *testing.T) {
	d, up := newFakeDisk(t), sampleUpload()
	d.addFile(filePath(up.FolderName, "a.pdf"), up.Data, up.DocID)
	for n := range listLimit - 1 {
		d.addFile(filePath(up.FolderName, fmt.Sprintf("b%03d.pdf", n)), []byte("other"), "other")
	}
	d.addFile(filePath(up.FolderName, "z.pdf"), up.Data, up.DocID)

	got, err := d.svc().Upload(t.Context(), "u", up)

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
		_, err := d.svc().Upload(t.Context(), "u", sampleUpload())
		require.ErrorContains(t, err, "503")
		require.NotErrorIs(t, err, ErrManual)
		require.Zero(t, d.count("PUT /href"))
	})
	t.Run("canceled before any write", func(t *testing.T) {
		d := newFakeDisk(t)
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		_, err := d.svc().Upload(ctx, "u", sampleUpload())
		require.ErrorIs(t, err, context.Canceled)
		require.Zero(t, d.count("PUT /href"))
	})
	t.Run("malformed successful metadata", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			require.Equal(t, http.MethodGet, r.Method)
			_, _ = w.Write([]byte(`{"type":"dir"}`))
		}))
		defer server.Close()
		_, err := New(fakeTokens{}, WithBaseURL(server.URL)).Upload(t.Context(), "u", sampleUpload())
		require.ErrorIs(t, err, ErrManual)
	})
}

func TestUpload_linkLockedDistinguishesTrafficLimitFromMaintenance(t *testing.T) {
	tests := []struct {
		name     string
		body     string
		terminal bool
	}{
		{"monthly traffic limit", `{"error":"UPLOAD_TRAFFIC_LIMIT_EXCEEDED"}`, true},
		{"temporary lock", `{}`, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := newFakeDisk(t)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/v1/disk/resources/upload" {
					w.WriteHeader(http.StatusLocked)
					_, _ = w.Write([]byte(tt.body))
					return
				}
				d.ServeHTTP(w, r)
			}))
			defer server.Close()

			file, err := New(fakeTokens{}, WithBaseURL(server.URL)).Upload(t.Context(), "u", sampleUpload())

			require.Error(t, err)
			require.Equal(t, tt.terminal, errors.Is(err, ErrManual))
			require.Empty(t, file.ID)
			require.Zero(t, d.count("PUT /href"))
		})
	}
}
