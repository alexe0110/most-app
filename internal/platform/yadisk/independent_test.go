package yadisk

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// putFault is how Disk's answer to the sent file goes wrong.
type putFault struct {
	name   string
	status int   // the answer; 0 for none
	err    error // the transport error without an answer
}

var (
	errTestTimeout = errors.New("deadline exceeded while awaiting headers")
	errTestReset   = errors.New("connection reset by peer")

	// unclearFaults do not tell whether the file was stored.
	unclearFaults = []putFault{
		{name: "202", status: http.StatusAccepted},
		{name: "204", status: http.StatusNoContent},
		{name: "500", status: http.StatusInternalServerError},
		{name: "503", status: http.StatusServiceUnavailable},
		{name: "timeout", err: errTestTimeout},
		{name: "broken connection", err: errTestReset},
	}
)

// faultyPut spoils the answers to the next times PUTs of a file. With landed the
// file still reaches the Disk.
type faultyPut struct {
	fault  putFault
	landed bool
	times  int
	after  func() // runs once the spoiled answer is on its way
}

func (f *faultyPut) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Path != "/href" || f.times == 0 {
		return http.DefaultTransport.RoundTrip(r)
	}
	f.times--
	if f.landed {
		resp, err := http.DefaultTransport.RoundTrip(r)
		if err != nil {
			return nil, err
		}
		_ = resp.Body.Close()
	}
	if f.after != nil {
		f.after()
	}
	if f.fault.err != nil {
		return nil, f.fault.err
	}
	return &http.Response{StatusCode: f.fault.status, Header: http.Header{}, Request: r, Body: io.NopCloser(strings.NewReader(""))}, nil
}

func newFaultyDisk(d *fakeDisk, tr *faultyPut) *Service {
	s := New(fakeTokens{}, WithBaseURL(d.url), WithHTTPClient(&http.Client{Transport: tr, Timeout: defaultTimeout}))
	s.confirmDelay = time.Millisecond
	return s
}

// requireOnlyCopy checks that the Disk holds up at want and nothing else.
func requireOnlyCopy(t *testing.T, d *fakeDisk, want string, up Upload) {
	t.Helper()
	require.Len(t, d.files, 1)
	require.NotNil(t, d.file(want))
	require.Equal(t, up.Data, d.file(want).data)
	requireNoMutations(t, d)
}

func TestPutIndependent_unclearAnswer(t *testing.T) {
	for _, f := range unclearFaults {
		for _, landed := range []bool{true, false} {
			name := f.name + "/lost"
			if landed {
				name = f.name + "/landed"
			}
			t.Run(name, func(t *testing.T) {
				d, up := newFakeDisk(t), sampleUpload()
				want := filePath(up.FolderName, up.Name)
				s := newFaultyDisk(d, &faultyPut{fault: f, landed: landed, times: 1})

				file, err := uploadForTest(t.Context(), s, up)

				require.Equal(t, want, file.ID)
				if landed {
					require.ErrorIs(t, err, ErrIndependentCopy, "the file is seen at its path")
					requireOnlyCopy(t, d, want, up)
					return
				}
				require.Error(t, err)
				for _, definite := range []error{ErrIndependentCopy, ErrUploadRefused, ErrStorageFull, ErrManual} {
					require.NotErrorIs(t, err, definite)
				}
				require.Empty(t, d.files)

				require.ErrorIs(t, s.ResumeIndependent(t.Context(), "u", file.ID, up), ErrIndependentCopy)
				requireOnlyCopy(t, d, want, up)
				require.Equal(t, 1, d.count("PUT /href"))
			})
		}
	}
}

func TestPutIndependent_definiteRefusal(t *testing.T) {
	tests := []struct {
		status int
		want   error
	}{
		{http.StatusBadRequest, ErrUploadRefused},
		{http.StatusUnauthorized, ErrUploadRefused},
		{http.StatusForbidden, ErrUploadRefused},
		{http.StatusConflict, ErrUploadRefused},
		{http.StatusRequestEntityTooLarge, ErrUploadRefused},
		{http.StatusTooManyRequests, ErrUploadRefused},
		{http.StatusInsufficientStorage, ErrStorageFull},
	}
	for _, tt := range tests {
		t.Run(http.StatusText(tt.status), func(t *testing.T) {
			d, up := newFakeDisk(t), sampleUpload()
			d.fail["PUT /href"] = tt.status

			_, err := uploadForTest(t.Context(), d.svc(), up)

			require.ErrorIs(t, err, tt.want)
			require.NotErrorIs(t, err, ErrManual)
			require.NotErrorIs(t, err, ErrAccessRevoked, "the signed link carries no grant")
			require.Equal(t, 2, d.count("GET /v1/disk/resources"), "only the lookups before the upload")
			require.Empty(t, d.files)
			requireNoMutations(t, d)
		})
	}
}

// A file accepted for later shows up while it is looked for.
func TestPutIndependent_waitsForAcceptedFile(t *testing.T) {
	d, up := newFakeDisk(t), sampleUpload()
	d.put202 = true
	s := d.svc()
	s.confirmDelay = 10 * time.Millisecond
	time.AfterFunc(15*time.Millisecond, d.land)

	file, err := uploadForTest(t.Context(), s, up)

	require.ErrorIs(t, err, ErrIndependentCopy)
	requireOnlyCopy(t, d, file.ID, up)
}

func TestPutIndependent_canceledJobStopsLooking(t *testing.T) {
	d, up := newFakeDisk(t), sampleUpload()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	s := newFaultyDisk(d, &faultyPut{fault: putFault{err: context.Canceled}, landed: true, times: 1, after: cancel})
	s.confirmDelay = time.Hour

	file, err := uploadForTest(ctx, s, up)

	require.ErrorIs(t, err, context.Canceled)
	require.NotErrorIs(t, err, ErrIndependentCopy)
	require.ErrorIs(t, s.ResumeIndependent(t.Context(), "u", file.ID, up), ErrIndependentCopy)
	require.Equal(t, 1, d.count("PUT /href"), "the file is there, so it is not sent again")
	requireOnlyCopy(t, d, file.ID, up)
}

func TestResumeIndependent(t *testing.T) {
	up := sampleUpload()
	locator := filePath("Работа", "old name.pdf") // the document was renamed and moved since
	other := []byte("someone else's")
	const link, meta = "GET /v1/disk/resources/upload", "GET /v1/disk/resources"
	tests := []struct {
		name  string
		setup func(d *fakeDisk)
		put   *faultyPut
		want  error // nil: not known yet, to be retried
		puts  int
		left  []byte // what is at the locator afterwards
	}{
		{"file is there", func(d *fakeDisk) { d.addFile(locator, up.Data, "") }, nil, ErrIndependentCopy, 0, up.Data},
		{"another file is there", func(d *fakeDisk) { d.addFile(locator, other, "") }, nil, ErrManual, 0, other},
		{"nothing there", func(*fakeDisk) {}, nil, ErrIndependentCopy, 1, up.Data},
		{"lookup fails", func(d *fakeDisk) { d.fail[meta] = http.StatusServiceUnavailable }, nil, nil, 0, nil},
		{"lookup refused", func(d *fakeDisk) { d.fail[meta] = http.StatusForbidden }, nil, nil, 0, nil},
		{"lookup without a grant", func(d *fakeDisk) { d.fail[meta] = http.StatusUnauthorized }, nil, ErrAccessRevoked, 0, nil},
		{"folder refused", func(d *fakeDisk) { d.fail["PUT /v1/disk/resources"] = http.StatusTooManyRequests }, nil, nil, 0, nil},
		{"link refused", func(d *fakeDisk) { d.fail[link] = http.StatusLocked }, nil, nil, 0, nil},
		{"the first upload is still on its way", func(d *fakeDisk) { d.fail[link] = http.StatusConflict }, nil, nil, 0, nil},
		{"no space", func(d *fakeDisk) { d.fail["PUT /href"] = http.StatusInsufficientStorage }, nil, ErrStorageFull, 1, nil},
		{"refusal says nothing about the first upload", func(d *fakeDisk) { d.fail["PUT /href"] = http.StatusConflict }, nil, nil, 1, nil},
		{"unclear again, landed", func(*fakeDisk) {}, &faultyPut{fault: putFault{err: errTestReset}, landed: true, times: 1}, ErrIndependentCopy, 1, up.Data},
		{"unclear again, lost", func(*fakeDisk) {}, &faultyPut{fault: putFault{err: errTestReset}, times: 1}, nil, 0, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := newFakeDisk(t)
			tt.setup(d)
			if tt.put == nil {
				tt.put = &faultyPut{}
			}

			err := newFaultyDisk(d, tt.put).ResumeIndependent(t.Context(), "u", locator, up)

			if tt.want != nil {
				require.ErrorIs(t, err, tt.want)
			} else {
				require.Error(t, err)
				for _, definite := range []error{ErrIndependentCopy, ErrUploadRefused, ErrStorageFull, ErrManual} {
					require.NotErrorIs(t, err, definite)
				}
			}
			require.Equal(t, tt.puts, d.count("PUT /href"))
			for _, c := range d.callsTo(link) {
				require.Equal(t, locator, c.diskPath, "only the reserved path")
				require.Equal(t, []string{"false"}, c.query["overwrite"])
			}
			if tt.left == nil {
				require.Empty(t, d.files)
			} else {
				require.Len(t, d.files, 1)
				require.Equal(t, tt.left, d.file(locator).data)
			}
			requireNoMutations(t, d)
		})
	}

	t.Run("invalid locator", func(t *testing.T) {
		d := newFakeDisk(t)
		require.ErrorIs(t, d.svc().ResumeIndependent(t.Context(), "u", "app:/", up), ErrManual)
		require.Empty(t, d.calls)
	})
}
