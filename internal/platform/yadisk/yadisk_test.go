package yadisk

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/oauth"
)

func TestEnsureFolder(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		exists  bool
		fail    int
		wantErr error
		plain   bool
		calls   int // 0: one
	}{
		{name: "created 201", exists: false},
		{name: "exists 409", exists: true},
		{name: "403 on create is storage full", fail: http.StatusForbidden, wantErr: ErrStorageFull},
		{name: "507 is storage full", fail: http.StatusInsufficientStorage, wantErr: ErrStorageFull},
		{name: "401 is revoked", fail: http.StatusUnauthorized, wantErr: ErrAccessRevoked, calls: 2},
		{name: "423 is plain", fail: http.StatusLocked, plain: true},
		{name: "429 is plain", fail: http.StatusTooManyRequests, plain: true},
		{name: "503 is plain", fail: http.StatusServiceUnavailable, plain: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			d := newFakeDisk(t)
			if tt.exists {
				d.folders["app:/Паспорт/"] = true
			}
			if tt.fail != 0 {
				d.fail["PUT /v1/disk/resources"] = tt.fail
			}

			err := d.svc().ensureFolder(context.Background(), &session{token: testToken}, "Паспорт")

			switch {
			case tt.wantErr != nil:
				require.ErrorIs(t, err, tt.wantErr)
			case tt.plain:
				require.ErrorContains(t, err, "status "+strconv.Itoa(tt.fail))
				for _, e := range []error{ErrStorageFull, ErrAccessRevoked, ErrFileNotFound} {
					require.NotErrorIs(t, err, e)
				}
			default:
				require.NoError(t, err)
				require.True(t, d.folders["app:/Паспорт/"])
			}
			calls := d.callsTo("PUT /v1/disk/resources")
			require.Len(t, calls, max(tt.calls, 1))
			require.Equal(t, "app:/Паспорт", calls[0].diskPath)
			require.Equal(t, "OAuth "+testToken, calls[0].auth)
		})
	}
}

func TestStatusErr(t *testing.T) {
	t.Parallel()
	tests := []struct {
		code int
		want error
	}{
		{http.StatusOK, nil},
		{http.StatusCreated, nil},
		{http.StatusAccepted, nil},
		{http.StatusNoContent, nil},
		{http.StatusUnauthorized, ErrAccessRevoked},
		{http.StatusForbidden, errForbidden},
		{http.StatusNotFound, errNotFound},
		{http.StatusConflict, errConflict},
		{http.StatusInsufficientStorage, ErrStorageFull},
		{http.StatusBadRequest, ErrManual},
		{http.StatusRequestEntityTooLarge, ErrManual},
	}
	for _, tt := range tests {
		t.Run(strconv.Itoa(tt.code), func(t *testing.T) {
			t.Parallel()
			require.ErrorIs(t, statusErr(tt.code), tt.want)
		})
	}
	for _, code := range []int{http.StatusLocked,
		http.StatusTooManyRequests, http.StatusInternalServerError, http.StatusServiceUnavailable} {
		require.EqualError(t, statusErr(code), "status "+strconv.Itoa(code))
	}
}

func TestSession_translatesOAuthErrors(t *testing.T) {
	t.Parallel()
	other := errors.New("db down")
	tests := []struct {
		name string
		in   error
		want error
	}{
		{"revoked", oauth.ErrAccessRevoked, ErrAccessRevoked},
		{"disconnected", oauth.ErrAccessDisconnected, ErrAccessDisconnected},
		{"other is wrapped", other, other},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			s := New(fakeTokens{err: tt.in}, WithBaseURL("http://127.0.0.1:1"))

			_, err := s.session(context.Background(), "u1")

			require.ErrorIs(t, err, tt.want)
		})
	}
}

// A token refused before its expiry is replaced once and serves the rest of the
// operation; what Disk says to the new one is final.
func TestDo_refusedToken(t *testing.T) {
	const renewed = "tok-NEW"
	tests := []struct {
		name         string
		tokens       fakeTokens
		fail         int // Disk's answer to the new token
		wantErr      error
		wantAuth     []string
		wantRejected []string
	}{
		{name: "new token works", tokens: fakeTokens{renewed: renewed},
			wantAuth: []string{testToken, renewed}, wantRejected: []string{testToken}},
		{name: "new token is refused too", tokens: fakeTokens{renewed: renewed}, fail: http.StatusUnauthorized, wantErr: ErrAccessRevoked,
			wantAuth: []string{testToken, renewed}, wantRejected: []string{testToken}},
		{name: "grant is gone", tokens: fakeTokens{renewErr: oauth.ErrAccessRevoked}, wantErr: ErrAccessRevoked,
			wantAuth: []string{testToken}, wantRejected: []string{testToken}},
		{name: "new consent meanwhile", tokens: fakeTokens{renewErr: oauth.ErrBindingChanged}, wantErr: oauth.ErrBindingChanged,
			wantAuth: []string{testToken}, wantRejected: []string{testToken}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := newFakeDisk(t)
			d.refuse = testToken
			var rejected []string
			tt.tokens.rejected = &rejected
			const create = "PUT /v1/disk/resources"
			if tt.fail != 0 {
				d.fail[create] = tt.fail
			}
			s := New(tt.tokens, WithBaseURL(d.url))
			sess, err := s.session(t.Context(), "u")
			require.NoError(t, err)

			err = s.ensureFolder(t.Context(), sess, "Паспорт")

			require.ErrorIs(t, err, tt.wantErr)
			var auth []string
			for _, c := range d.callsTo(create) {
				auth = append(auth, strings.TrimPrefix(c.auth, "OAuth "))
			}
			require.Equal(t, tt.wantAuth, auth)
			require.Equal(t, tt.wantRejected, rejected)
			if tt.wantErr == nil {
				require.NoError(t, s.ensureFolder(t.Context(), sess, "Работа"))
				require.Len(t, d.callsTo(create), 3, "the new token is used from now on")
			}
		})
	}
}

func debugLog(buf *bytes.Buffer) *slog.Logger {
	return slog.New(slog.NewJSONHandler(buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
}

// Neither errors nor the Debug trace carry the path (file names), the URL,
// the token or the response body.
func TestDo_noLeaks(t *testing.T) {
	t.Parallel()
	leaks := []string{"Паспорт", "%D0", "scan.pdf", "SECRETBODY", "path=", testToken, "OAuth"}
	tests := []struct {
		name string
		url  func(d *fakeDisk) string
	}{
		// Port 1 is never listened on: the dial fails and *url.Error carries the URL.
		{"transport error", func(*fakeDisk) string { return "http://127.0.0.1:1" }},
		// A control character fails the URL parse before anything is sent.
		{"invalid URL", func(*fakeDisk) string { return "http://127.0.0.1:1/\x7f" }},
		{"non-2xx with body", func(d *fakeDisk) string {
			d.fail["PUT /v1/disk/resources"] = http.StatusInternalServerError
			return d.url
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			d := newFakeDisk(t)
			base := tt.url(d)
			var buf bytes.Buffer
			s := New(fakeTokens{}, WithBaseURL(base), WithLogger(debugLog(&buf)))

			err := s.ensureFolder(context.Background(), &session{token: testToken}, "Паспорт/scan.pdf")

			require.Error(t, err)
			require.NotContains(t, err.Error(), base)
			out := buf.String()
			require.Contains(t, out, `"op":"folder.create"`)
			require.Contains(t, out, `"duration_ms"`)
			require.NotContains(t, out, base)
			for _, leak := range leaks {
				require.NotContains(t, err.Error(), leak)
				require.NotContains(t, out, leak)
			}
		})
	}
}

func TestNameVariant(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		n    int
		want string
	}{
		{"scan.pdf", 0, "scan.pdf"},
		{"scan.pdf", 1, "scan (1).pdf"},
		{"scan", 2, "scan (2)"},
		{"a.b.pdf", 3, "a.b (3).pdf"},
		{".bashrc", 1, ".bashrc (1)"},
		{".hidden.txt", 1, ".hidden (1).txt"},
		{"Отчёт.pdf", 1, "Отчёт (1).pdf"},
	}
	for _, tt := range tests {
		require.Equal(t, tt.want, nameVariant(tt.name, tt.n))
	}
}

func TestFolderOf(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		remoteID string
		want     string
		wantOK   bool
	}{
		{"file in a category folder", "app:/Паспорт и ID/a.pdf", "Паспорт и ID", true},
		{"nested folder", "app:/Авто/2026/a.pdf", "Авто/2026", true},
		{"file at the app root", "app:/a.pdf", "", false},
		{"no app prefix", "disk:/Приложения/Most Files/Авто/a.pdf", "", false},
		{"empty", "", "", false},
		{"absolute after prefix", "app://a.pdf", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, ok := FolderOf(tt.remoteID)
			require.Equal(t, tt.wantOK, ok)
			require.Equal(t, tt.want, got)
		})
	}
}

func TestDo_contextCanceled(t *testing.T) {
	t.Parallel()
	d := newFakeDisk(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := d.svc().PrepareUpload(ctx, "u1", sampleUpload())

	require.ErrorIs(t, err, context.Canceled)
	require.NotContains(t, err.Error(), "Паспорт")
	require.NotContains(t, err.Error(), "scan.pdf")
	require.Zero(t, d.count("PUT /href"))
}

// bodyProbe records whether the response body was read to its end before Close:
// an unread body keeps the connection from going back to the pool.
type bodyProbe struct {
	io.ReadCloser
	eof, closed bool
}

func (b *bodyProbe) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if errors.Is(err, io.EOF) {
		b.eof = true
	}
	return n, err
}

func (b *bodyProbe) Close() error {
	b.closed = true
	return b.ReadCloser.Close()
}

type probeTransport struct{ last *bodyProbe }

func (p *probeTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	resp, err := http.DefaultTransport.RoundTrip(r)
	if err == nil {
		p.last = &bodyProbe{ReadCloser: resp.Body}
		resp.Body = p.last
	}
	return resp, err
}

func TestDo_drainsAndClosesBody(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		status int
		body   string
	}{
		{"201 with a body that is discarded", http.StatusCreated, `{"href":"x","method":"GET"}`},
		{"409 with an error body", http.StatusConflict, `{"message":"exists"}`},
		{"204 without a body", http.StatusNoContent, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tt.status)
				_, _ = io.WriteString(w, tt.body)
			}))
			t.Cleanup(srv.Close)
			probe := &probeTransport{}
			s := New(fakeTokens{}, WithBaseURL(srv.URL), WithHTTPClient(&http.Client{Transport: probe, Timeout: time.Second}))

			_, _ = s.do(context.Background(), request{op: "t", method: http.MethodPut, url: srv.URL, sess: &session{token: testToken}})

			require.True(t, probe.last.closed)
			require.True(t, probe.last.eof)
		})
	}
}

func TestNew_defaultHTTPClientHasTimeout(t *testing.T) {
	t.Parallel()
	s := New(fakeTokens{})
	require.NotSame(t, http.DefaultClient, s.httpc)
	require.Equal(t, defaultTimeout, s.httpc.Timeout)
	require.Equal(t, defaultBaseURL, s.baseURL)
}
