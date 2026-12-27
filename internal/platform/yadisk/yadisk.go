package yadisk

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/alexe0110/most-app/internal/platform/oauth"
)

const (
	defaultBaseURL = "https://cloud-api.yandex.net"
	// defaultTimeout bounds one request; the largest is a 20 MB upload.
	defaultTimeout = 60 * time.Second
	appRoot        = "app:/"
	resourcesPath  = "/v1/disk/resources"
	maxNameTries   = 50
	docIDProperty  = "most_doc_id" // custom_properties key marking the source document
	maxDrain       = 2 << 10       // bytes of a response body read before Close
)

// Tokens hands out a fresh access token for a user. Token refresh and revoke
// detection live in platform/oauth; declared here, implemented in wiring.
type Tokens interface {
	AccessToken(ctx context.Context, userID string) (string, error)
	// RenewAccessToken returns another token than rejected, which Disk refused.
	RenewAccessToken(ctx context.Context, userID, rejected string) (string, error)
}

// ErrAccessRevoked means Yandex rejected the grant (revoked / 401). The caller
// translates it into its own domain meaning and should not retry.
var ErrAccessRevoked = errors.New("yadisk: access revoked")

// ErrAccessDisconnected means the user disconnected Yandex Disk themselves. The
// caller should fall back silently, without asking to reconnect.
var ErrAccessDisconnected = errors.New("yadisk: access disconnected by user")

// ErrStorageFull means the user's Disk has no free space (507, or 403 on a write).
// Retrying cannot help until the user frees space.
var ErrStorageFull = errors.New("yadisk: storage full")

// ErrFileNotFound means the file itself is gone from the Disk (404). The caller
// maps it to its own "remote missing" meaning.
var ErrFileNotFound = errors.New("yadisk: file not found")

// Internal signals for statuses whose meaning depends on the operation.
var (
	errNotFound  = errors.New("yadisk: not found")
	errConflict  = errors.New("yadisk: already exists")
	errForbidden = errors.New("yadisk: forbidden")
)

// Service talks to the user's Yandex Disk. Construct it with New.
type Service struct {
	tokens  Tokens
	httpc   *http.Client
	baseURL string
	log     *slog.Logger

	confirmDelay time.Duration // tests shorten it
}

// Option overrides a Service default.
type Option func(*Service)

// WithBaseURL overrides the API base (scheme+host, no trailing slash) for tests.
func WithBaseURL(u string) Option { return func(s *Service) { s.baseURL = u } }

// WithLogger sets the logger for Disk API call traces (Debug level).
func WithLogger(l *slog.Logger) Option { return func(s *Service) { s.log = l } }

// WithHTTPClient replaces the HTTP client; it must carry its own timeout.
func WithHTTPClient(c *http.Client) Option { return func(s *Service) { s.httpc = c } }

// New builds the Service.
func New(tokens Tokens, opts ...Option) *Service {
	s := &Service{tokens: tokens, baseURL: defaultBaseURL, confirmDelay: confirmDelay}
	for _, o := range opts {
		o(s)
	}
	if s.httpc == nil {
		s.httpc = &http.Client{Timeout: defaultTimeout}
	}
	if s.log == nil {
		s.log = slog.New(slog.DiscardHandler)
	}
	return s
}

// resource is the part of a Disk resource the client reads.
type resource struct {
	Name             string         `json:"name"`
	Type             string         `json:"type"`
	MD5              string         `json:"md5"`
	Size             *int64         `json:"size"`
	CustomProperties map[string]any `json:"custom_properties"`
}

// docID returns the most_doc_id mark, "" if absent or not a string.
func (r resource) docID() string {
	id, _ := r.CustomProperties[docIDProperty].(string)
	return id
}

// session is the access of one operation to the user's Disk.
type session struct{ userID, token string }

// session opens an operation, translating oauth errors.
func (s *Service) session(ctx context.Context, userID string) (*session, error) {
	tok, err := s.tokens.AccessToken(ctx, userID)
	if err != nil {
		return nil, tokenErr(err)
	}
	return &session{userID: userID, token: tok}, nil
}

func tokenErr(err error) error {
	switch {
	case errors.Is(err, oauth.ErrAccessRevoked):
		return ErrAccessRevoked
	case errors.Is(err, oauth.ErrAccessDisconnected):
		return ErrAccessDisconnected
	}
	return fmt.Errorf("yadisk token: %w", err)
}

// folderPath and filePath build remote ids from what we asked for, never from
// the "disk:/Приложения/..." paths in responses: those depend on the app
// folder's name, which the app does not control.
func folderPath(folder string) string { return appRoot + folder }

func filePath(folder, name string) string { return appRoot + folder + "/" + name }

// FolderOf is the folder of a file's remote id, relative to the app folder
// ("Паспорт и ID" for "app:/Паспорт и ID/a.pdf"). It reports false for an id
// that is not a file inside a folder of the app folder.
func FolderOf(remoteID string) (string, bool) {
	rel, ok := strings.CutPrefix(remoteID, appRoot)
	if !ok {
		return "", false
	}
	parts := strings.Split(rel, "/")
	if len(parts) < 2 {
		return "", false
	}
	for _, part := range parts {
		if !validSegment(part) {
			return "", false
		}
	}
	return strings.Join(parts[:len(parts)-1], "/"), true
}

// nameVariant returns name for n == 0, else "name (n).ext". A copy of the
// naming in gdrive.uniqueName: importing platform/gdrive for one function would
// pull the Google API client into this package.
func nameVariant(name string, n int) string {
	if n == 0 {
		return name
	}
	ext := path.Ext(name)
	if ext == name { // a dotfile such as ".bashrc" has no extension
		ext = ""
	}
	return strings.TrimSuffix(name, ext) + " (" + strconv.Itoa(n) + ")" + ext
}

// resourceURL builds an API URL for endpoint (under /v1/disk/resources) with params.
func (s *Service) resourceURL(endpoint string, v url.Values) string {
	return s.baseURL + resourcesPath + endpoint + "?" + v.Encode()
}

// ensureFolder creates the category folder. 409 (already there) is success too:
// the API docs do not say which of 201/409 an existing folder gets.
func (s *Service) ensureFolder(ctx context.Context, sess *session, folder string) error {
	_, err := s.do(ctx, request{
		op: "folder.create", method: http.MethodPut, sess: sess,
		url: s.resourceURL("", url.Values{"path": {folderPath(folder)}}),
	})
	switch {
	case err == nil, errors.Is(err, errConflict):
		return nil
	default:
		return fmt.Errorf("yadisk create folder: %w", writeErr(err))
	}
}

// meta reads a resource; a 404 stays errNotFound for the caller to interpret.
func (s *Service) meta(ctx context.Context, sess *session, p, fields string) (resource, error) {
	var out resource
	_, err := s.do(ctx, request{
		op: "resource.get", method: http.MethodGet, sess: sess, out: &out,
		url: s.resourceURL("", url.Values{"path": {p}, "fields": {fields}}),
	})
	return out, err
}

// writeErr turns a 403 on a write (create folder, upload) into ErrStorageFull:
// that is what the API docs give it for those methods.
func writeErr(err error) error {
	if errors.Is(err, errForbidden) {
		return ErrStorageFull
	}
	if errors.Is(err, errConflict) || errors.Is(err, errNotFound) {
		return fmt.Errorf("yadisk locator unavailable: %w", ErrManual)
	}
	return err
}

// fileErr maps the internal 404 signal to ErrFileNotFound and wraps the rest.
func fileErr(msg string, err error) error {
	switch {
	case errors.Is(err, errNotFound):
		return ErrFileNotFound
	case errors.Is(err, errForbidden), errors.Is(err, errConflict):
		return fmt.Errorf("%s: %w", msg, ErrManual)
	}
	return fmt.Errorf("%s: %w", msg, err)
}

// request is one API call. Without a session it carries no Authorization header
// (the upload href is pre-signed); a nil out discards the response body.
type request struct {
	op          string
	method      string
	url         string
	sess        *session
	contentType string
	body        io.Reader
	out         any
}

// do performs one request and returns the HTTP status. 401 maps to
// ErrAccessRevoked (a plain error if no token was sent), 507 to ErrStorageFull,
// 403/404/409 to internal signals; other non-2xx carry only the status.
//
// Disk may withdraw a token before its expiry, and that alone does not mean the
// grant is gone: after a 401 the request is sent once more with a new token, and
// that answer is final. A body can be read only once, but no request has both a
// body and a token.
func (s *Service) do(ctx context.Context, r request) (int, error) {
	status, err := s.trace(ctx, r)
	if status != http.StatusUnauthorized || r.sess == nil || r.body != nil {
		return status, err
	}
	tok, err := s.tokens.RenewAccessToken(ctx, r.sess.userID, r.sess.token)
	if err != nil {
		return status, tokenErr(err)
	}
	r.sess.token = tok
	return s.trace(ctx, r)
}

// trace logs the request at Debug with op, status and duration (never URL or
// body: paths are file names).
func (s *Service) trace(ctx context.Context, r request) (int, error) {
	start := time.Now()
	status, err := s.roundTrip(ctx, r)
	attrs := []any{"op", r.op, "http_status", status, "duration_ms", time.Since(start).Milliseconds()}
	if err != nil {
		attrs = append(attrs, "err", err)
	}
	s.log.DebugContext(ctx, "yadisk api", attrs...)
	return status, err
}

// roundTrip runs the request and returns the HTTP status (0 if none was received).
func (s *Service) roundTrip(ctx context.Context, r request) (int, error) {
	req, err := http.NewRequestWithContext(ctx, r.method, r.url, r.body)
	if err != nil {
		return 0, fmt.Errorf("build request: %w", redactURL(err))
	}
	if r.sess != nil {
		req.Header.Set("Authorization", "OAuth "+r.sess.token)
	}
	if r.contentType != "" {
		req.Header.Set("Content-Type", r.contentType)
	}
	resp, err := s.httpc.Do(req)
	if err != nil {
		return 0, fmt.Errorf("send request: %w", redactURL(err))
	}
	defer func() {
		// Drain a bounded part so the connection can be reused; best effort,
		// the status is what matters.
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxDrain))
		_ = resp.Body.Close()
	}()

	// The body is never put into an error: it may name the file.
	if resp.StatusCode == http.StatusUnauthorized && r.sess == nil {
		// Sent without a token (the signed upload link): a 401 says nothing
		// about the user's grant, so it stays a plain error.
		return resp.StatusCode, fmt.Errorf("status %d", resp.StatusCode)
	}
	if err := statusErr(resp.StatusCode); err != nil {
		return resp.StatusCode, err
	}
	if r.out == nil {
		return resp.StatusCode, nil
	}
	if resp.StatusCode != http.StatusOK {
		return resp.StatusCode, fmt.Errorf("unexpected read status %d: %w", resp.StatusCode, ErrManual)
	}
	if err := json.NewDecoder(resp.Body).Decode(r.out); err != nil {
		if errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return resp.StatusCode, fmt.Errorf("read response: %w", err)
		}
		return resp.StatusCode, fmt.Errorf("invalid response metadata: %w", ErrManual)
	}
	return resp.StatusCode, nil
}

// redactURL hides the URL inside a *url.Error: it carries the file path (or a
// signed upload link) and the error travels up to a logger.
func redactURL(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		ue.URL = "<redacted>"
	}
	return err
}

// statusErr maps non-2xx statuses. Only temporary provider failures are retried.
func statusErr(code int) error {
	switch {
	case code >= 200 && code <= 299:
		return nil
	case code == http.StatusUnauthorized:
		return ErrAccessRevoked
	case code == http.StatusInsufficientStorage:
		return ErrStorageFull
	case code == http.StatusForbidden:
		return errForbidden
	case code == http.StatusNotFound:
		return errNotFound
	case code == http.StatusConflict:
		return errConflict
	case code == http.StatusRequestTimeout || code == http.StatusLocked ||
		code == http.StatusTooEarly || code == http.StatusTooManyRequests || code >= 500:
		return fmt.Errorf("status %d", code)
	default:
		return fmt.Errorf("status %d: %w", code, ErrManual)
	}
}
