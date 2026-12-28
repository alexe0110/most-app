package gdrive

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/alexe0110/most-app/internal/platform/oauth"
)

// fault is how Drive's answer to a call goes wrong.
type fault struct {
	name   string
	status int   // the answer; 0 for none
	err    error // the transport error without an answer
	body   string
}

// refused reports that Drive answered with a refusal, or the call had no grant
// to go with, so it changed nothing.
func (f fault) refused() bool {
	return f.status >= 400 && f.status < 500 || errors.Is(f.err, oauth.ErrAccessRevoked)
}

var (
	faultRateLimited = fault{name: "429", status: http.StatusTooManyRequests}
	faultUnavailable = fault{name: "503", status: http.StatusServiceUnavailable}
	faultTimeout     = fault{name: "timeout", err: errors.New("deadline exceeded while awaiting headers")}
	faultBroken      = fault{name: "broken connection", err: errors.New("connection reset by peer")}
	faultGrantGone   = fault{name: "grant gone", err: oauth.ErrAccessRevoked}
	faultNoID        = fault{name: "200 without an id", status: http.StatusOK, body: `{}`}
	faultCutBody     = fault{name: "200 cut short", status: http.StatusOK, body: `{"id":`}
)

// driveCall names one kind of request to Drive.
type driveCall func(*http.Request) bool

func isFolderCreate(r *http.Request) bool {
	return r.Method == http.MethodPost && r.URL.Path == "/drive/v3/files"
}

// faultyTransport spoils the answers to the calls it matches, times times. With
// landed the request itself still reaches the server.
type faultyTransport struct {
	match  driveCall
	fault  fault
	landed bool
	times  int
	seen   int // calls matched
}

func (f *faultyTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if !f.match(r) {
		return http.DefaultTransport.RoundTrip(r)
	}
	f.seen++
	if f.times == 0 {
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
	if f.fault.err != nil {
		return nil, f.fault.err
	}
	return &http.Response{
		StatusCode: f.fault.status, Header: http.Header{}, Request: r,
		Body: io.NopCloser(strings.NewReader(f.fault.body)),
	}, nil
}

// newFaultyService is a Service whose calls go through tr and whose folder
// creation is guarded, as in production.
func newFaultyService(t *testing.T, d *fakeDrive, cache FolderCache, tr *faultyTransport) *Service {
	t.Helper()
	httpc := &http.Client{Transport: tr}
	return newService(t, d, clientFunc(func() *http.Client { return httpc }), cache, WithFolderLocker(openLocker{}))
}
