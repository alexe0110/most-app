package gdrive

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/alexe0110/most-app/internal/platform/oauth"
)

const (
	// DefaultRootFolder is the root folder name used unless WithRootFolder says otherwise.
	// It stays «Most Docs» although the bot is now Most Files: existing users'
	// files are in a folder of this name, which the bot finds by name, so a new
	// name could start a second root folder beside theirs.
	DefaultRootFolder = "Most Docs"
	defaultBaseURL    = "https://www.googleapis.com"
	folderMIME        = "application/vnd.google-apps.folder"
	maxNameTries      = 50
	docIDProperty     = "most_doc_id" // appProperties key marking the source document
	maxErrBody        = 2 << 10
	// requestTimeout bounds one request; the largest is a 20 MB upload. Without
	// it a hung connection would hold the worker until the job's own deadline.
	requestTimeout = 60 * time.Second
)

// Clients hands out an authenticated *http.Client for a user. Token refresh and
// revoke detection live in platform/oauth; declared here, implemented in wiring.
type Clients interface {
	Client(ctx context.Context, userID string) (*http.Client, error)
}

// ErrAccessRevoked means Google rejected the grant (revoked / 401). The caller
// translates it into its own domain meaning and should not retry.
var ErrAccessRevoked = errors.New("gdrive: access revoked")

// ErrAccessDisconnected means the user disconnected Drive themselves. The caller
// should fall back silently, without asking to reconnect.
var ErrAccessDisconnected = errors.New("gdrive: access disconnected by user")

// ErrStorageFull means the user's Drive has no free space (403 storageQuotaExceeded).
// Retrying cannot help until the user frees space.
var ErrStorageFull = errors.New("gdrive: storage full")

// ErrFileNotFound means the file itself is gone from Drive (404). The caller maps
// it to its own "remote missing" meaning.
var ErrFileNotFound = errors.New("gdrive: file not found")

// ErrFileTrashed means the file is in the Drive trash, whoever put it there.
var ErrFileTrashed = fmt.Errorf("%w: in the trash", ErrFileNotFound)

// ErrNotOwner means Drive cannot confirm the current account owns the file.
var ErrNotOwner = errors.New("gdrive: file owner differs")

// ErrUploadUnclear means the file may be in Drive although Upload failed: Drive
// did not say for certain that it refused the file, or a file of the document is
// there and could not be put in its place. Any other error of Upload means it
// stored nothing. The cause stays in the chain.
var ErrUploadUnclear = errors.New("gdrive: file may be stored")

// ErrUploadNotListed means Upload was only to look for the file of an earlier one
// and Drive does not list it: it may still appear.
var ErrUploadNotListed = errors.New("gdrive: earlier upload not listed")

// errNotFound is an internal signal for a 404 response.
var errNotFound = errors.New("gdrive: not found")

// errPartialList means Drive did not look through everything: what it left out
// must not be taken for missing. Asking again may give the whole answer.
var errPartialList = errors.New("gdrive: partial file list")

// statusError is a non-2xx answer with no meaning of its own.
type statusError int

func (e statusError) Error() string { return "status " + strconv.Itoa(int(e)) }

// refused reports that Drive answered the call with a 4xx, or there was no grant
// to send it with: it did not carry it out. Any other failure leaves the outcome of a write unknown.
func refused(err error) bool {
	var status statusError
	if errors.As(err, &status) {
		return status >= 400 && status < 500
	}
	return errors.Is(err, errNotFound) || errors.Is(err, ErrAccessRevoked) || errors.Is(err, ErrAccessDisconnected) ||
		errors.Is(err, ErrStorageFull)
}

// Service uploads files to the user's Drive. Construct it with New.
type Service struct {
	clients Clients
	cache   FolderCache
	baseURL string
	log     *slog.Logger

	folderLocker FolderLocker
	rootFolder   string // Drive root folder name
}

// FolderLocker coordinates folder creation and file naming across processes.
type FolderLocker interface {
	Acquire(context.Context, string) (context.Context, func(), error)
}

// WithFolderLocker serializes folder creation and file naming across processes.
func WithFolderLocker(locker FolderLocker) Option {
	return func(s *Service) { s.folderLocker = locker }
}

// Option overrides a Service default.
type Option func(*Service)

// WithBaseURL overrides the Google API base (scheme+host, no trailing slash) for tests.
func WithBaseURL(u string) Option { return func(s *Service) { s.baseURL = u } }

// WithLogger sets the logger for Drive API call traces (Debug level).
func WithLogger(l *slog.Logger) Option { return func(s *Service) { s.log = l } }

// WithRootFolder sets the name of the Drive root folder. An empty name keeps
// DefaultRootFolder.
func WithRootFolder(name string) Option {
	return func(s *Service) {
		if name != "" {
			s.rootFolder = name
		}
	}
}

// New builds the Service.
func New(clients Clients, cache FolderCache, opts ...Option) *Service {
	s := &Service{clients: clients, cache: cache, baseURL: defaultBaseURL, rootFolder: DefaultRootFolder}
	for _, o := range opts {
		o(s)
	}
	if s.log == nil {
		s.log = slog.New(slog.DiscardHandler)
	}
	return s
}

// Upload is a file to put into "<root>/<FolderName>".
type Upload struct {
	Account    string // opaque key of the connection's account for FolderCache ("" skips it)
	CacheKey   string // stable key for FolderCache (the category slug)
	FolderName string // human folder name under the root folder (e.g. "Паспорт и ID")
	Name       string // desired file name
	MIME       string // content type of Data (may be "")
	Data       []byte
	DocID      string // stable document id, written to Drive appProperties for idempotent re-upload
	// FindOnly sends no file: it puts the one an earlier upload left for DocID in
	// its place, or fails with ErrUploadNotListed.
	FindOnly bool
}

// File is an uploaded Drive file.
type File struct {
	ID string
}

// Upload stores the file in the user's category folder and returns its id. With
// a DocID it is safe to repeat after a lost answer (ErrUploadUnclear) once Drive
// had the time to list the file: it is looked up first.
func (s *Service) Upload(ctx context.Context, userID string, up Upload) (File, error) {
	httpc, err := s.client(ctx, userID)
	if err != nil {
		return File{}, err
	}

	f, err := s.resolveAndUpload(ctx, httpc, userID, up)
	if errors.Is(err, errNotFound) {
		found := errors.Is(err, ErrUploadUnclear) // it was the placing that failed
		// A cached folder passed the alive-check but vanished before use (race):
		// drop the category cache and retry the whole resolve+upload once.
		// The root folder is not cached (its cacheKey is empty), so the
		// retry re-resolves it via findFolder and needs no separate cache reset.
		if slot := (folderSlot{userID, up.Account, up.CacheKey}); slot.cached() {
			if derr := s.cache.DeleteFolderID(ctx, userID, up.Account, up.CacheKey); derr != nil {
				return File{}, unclearIf(found, fmt.Errorf("reset folder cache: %w", derr))
			}
			s.log.InfoContext(ctx, "drive folder cache reset", "user_id", userID, "reason", "stale_folder")
		}
		f, err = s.resolveAndUpload(ctx, httpc, userID, up)
		err = unclearIf(found, err)
	}
	if err != nil {
		return File{}, err
	}
	return f, nil
}

// unclearIf marks err with ErrUploadUnclear when the file may be stored.
func unclearIf(stored bool, err error) error {
	if err == nil || !stored || errors.Is(err, ErrUploadUnclear) {
		return err
	}
	return fmt.Errorf("%w: %w", ErrUploadUnclear, err)
}

// client returns an authenticated HTTP client whose requests end, translating
// oauth errors.
func (s *Service) client(ctx context.Context, userID string) (*http.Client, error) {
	httpc, err := s.clients.Client(ctx, userID)
	if err != nil {
		if lost := accessErr(err); lost != nil {
			return nil, lost
		}
		return nil, fmt.Errorf("drive client: %w", err)
	}
	bounded := *httpc
	bounded.Timeout = requestTimeout
	return &bounded, nil
}

// accessErr is the package's error for a grant that is gone, nil for any other err.
func accessErr(err error) error {
	switch {
	case errors.Is(err, oauth.ErrAccessRevoked):
		return ErrAccessRevoked
	case errors.Is(err, oauth.ErrAccessDisconnected):
		return ErrAccessDisconnected
	}
	return nil
}

// resolveAndUpload resolves the root and category folders, then uploads the
// file unless a previous attempt already did.
func (s *Service) resolveAndUpload(ctx context.Context, httpc *http.Client, userID string, up Upload) (File, error) {
	var (
		f     listedFile
		found bool
		err   error
	)
	if up.FindOnly {
		// Without the file there is nothing to make a folder for.
		f, found, err = s.findFileByDocID(ctx, httpc, up.DocID)
		if err != nil {
			return File{}, fmt.Errorf("find uploaded file: %w", err)
		}
		if !found {
			return File{}, ErrUploadNotListed
		}
	}
	folderID, err := s.resolveFolder(ctx, httpc, folderSlot{userID, up.Account, up.CacheKey}, up.FolderName)
	if err != nil {
		return File{}, unclearIf(found, fmt.Errorf("ensure category folder: %w", err))
	}

	if up.DocID != "" && !found {
		// A previous attempt may have uploaded the file and died before saving
		// the result; reuse that file instead of creating "name (1)".
		f, found, err = s.findFileByDocID(ctx, httpc, up.DocID)
		if err != nil {
			return File{}, fmt.Errorf("find uploaded file: %w", err)
		}
	}
	if found {
		// A 404 here is errNotFound, retried by Upload with a fresh folder.
		if err := s.place(ctx, httpc, f.ID, f.fileMeta, folderID, up.Name); err != nil {
			return File{}, unclearIf(true, fmt.Errorf("place uploaded file: %w", err))
		}
		return File{ID: f.ID}, nil
	}

	ctx, release, err := s.lockNames(ctx, folderID)
	if err != nil {
		return File{}, fmt.Errorf("lock upload names: %w", err)
	}
	defer release()
	name, err := s.uniqueName(ctx, httpc, folderID, up.Name, "")
	if err != nil {
		return File{}, fmt.Errorf("pick file name: %w", err)
	}
	return s.upload(ctx, httpc, folderID, name, up)
}

// uniqueName inserts " (n)" before the extension ("scan (1).pdf") until no non-trashed file in the folder has the name.
// The file excludeID (may be "") does not count as a collision with itself.
func (s *Service) uniqueName(ctx context.Context, httpc *http.Client, folderID, name, excludeID string) (string, error) {
	candidate := name
	ext := path.Ext(name)
	base := strings.TrimSuffix(name, ext)
	for i := 1; i <= maxNameTries; i++ {
		q := fmt.Sprintf("name='%s' and '%s' in parents and trashed=false", escapeQuery(candidate), folderID)
		files, err := s.list(ctx, httpc, q, "")
		if err != nil {
			return "", fmt.Errorf("drive check name: %w", err)
		}
		if !hasOther(files, excludeID) {
			return candidate, nil
		}
		candidate = base + " (" + strconv.Itoa(i) + ")" + ext
	}
	return candidate, nil
}

func hasOther(ids []string, excludeID string) bool {
	for _, id := range ids {
		if id != excludeID {
			return true
		}
	}
	return false
}

// list runs a files.list query and returns the matching ids. A non-empty
// orderBy sorts the result (e.g. "createdTime" puts the oldest file first).
func (s *Service) list(ctx context.Context, httpc *http.Client, q, orderBy string) ([]string, error) {
	v := url.Values{}
	v.Set("q", q)
	v.Set("fields", "nextPageToken,incompleteSearch,files(id,name)")
	v.Set("spaces", "drive")
	if orderBy != "" {
		v.Set("orderBy", orderBy)
	}

	var out struct {
		NextPageToken    string `json:"nextPageToken"`
		IncompleteSearch bool   `json:"incompleteSearch"`
		Files            []struct {
			ID string `json:"id"`
		} `json:"files"`
	}
	if err := s.do(ctx, "files.list", httpc, http.MethodGet, s.baseURL+"/drive/v3/files?"+v.Encode(), "", nil, &out); err != nil {
		return nil, err
	}
	if out.NextPageToken != "" || out.IncompleteSearch {
		return nil, errPartialList
	}
	ids := make([]string, 0, len(out.Files))
	for _, f := range out.Files {
		ids = append(ids, f.ID)
	}
	return ids, nil
}

// listedFile is a files.list entry with the metadata place needs.
type listedFile struct {
	ID string `json:"id"`
	fileMeta
}

// findFileByDocID looks for a file previously uploaded for the document, marked
// with the most_doc_id appProperty. It searches every folder: the file may sit
// in another category's folder when the category changed while another cloud
// was active. drive.file scope only shows app-created files, so the lookup
// stays within the bot's own uploads.
func (s *Service) findFileByDocID(ctx context.Context, httpc *http.Client, docID string) (listedFile, bool, error) {
	q := fmt.Sprintf("appProperties has { key='%s' and value='%s' } and trashed=false and 'me' in owners",
		docIDProperty, escapeQuery(docID))
	v := url.Values{}
	v.Set("q", q)
	v.Set("fields", "nextPageToken,incompleteSearch,files(id,name,parents,ownedByMe)")
	v.Set("spaces", "drive")

	var out struct {
		NextPageToken    string       `json:"nextPageToken"`
		IncompleteSearch bool         `json:"incompleteSearch"`
		Files            []listedFile `json:"files"`
	}
	if err := s.do(ctx, "files.list", httpc, http.MethodGet, s.baseURL+"/drive/v3/files?"+v.Encode(), "", nil, &out); err != nil {
		return listedFile{}, false, fmt.Errorf("drive find by doc id: %w", err)
	}
	if out.NextPageToken != "" || out.IncompleteSearch {
		return listedFile{}, false, errPartialList
	}
	if len(out.Files) == 0 {
		return listedFile{}, false, nil
	}
	if len(out.Files) > 1 {
		return listedFile{}, false, unclearIf(true, ErrNotOwner)
	}
	return out.Files[0], true, nil
}

// upload sends the file as multipart/related: JSON metadata, then the bytes.
func (s *Service) upload(ctx context.Context, httpc *http.Client, folderID, name string, up Upload) (File, error) {
	md := map[string]any{"name": name, "parents": []string{folderID}}
	if up.DocID != "" {
		md["appProperties"] = map[string]string{docIDProperty: up.DocID}
	}
	body, ct, err := multipartBody(md, up.MIME, up.Data)
	if err != nil {
		return File{}, err
	}

	var out struct {
		ID string `json:"id"`
	}
	u := s.baseURL + "/upload/drive/v3/files?uploadType=multipart&fields=id"
	if err := s.do(ctx, "files.upload", httpc, http.MethodPost, u, ct, body, &out); err != nil {
		return File{}, unclearIf(!refused(err), fmt.Errorf("drive upload: %w", err))
	}
	if out.ID == "" {
		return File{}, unclearIf(true, errors.New("drive upload: no id in the answer"))
	}
	return File{ID: out.ID}, nil
}

// multipartBody builds a multipart/related body: JSON metadata, then the bytes.
func multipartBody(md map[string]any, mime string, data []byte) (io.Reader, string, error) {
	meta, err := json.Marshal(md)
	if err != nil {
		return nil, "", fmt.Errorf("encode metadata: %w", err)
	}
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	metaHdr := textproto.MIMEHeader{"Content-Type": {"application/json; charset=UTF-8"}}
	if err := writePart(mw, metaHdr, meta); err != nil {
		return nil, "", err
	}
	dataHdr := textproto.MIMEHeader{}
	if mime != "" {
		dataHdr.Set("Content-Type", mime)
	}
	if err := writePart(mw, dataHdr, data); err != nil {
		return nil, "", err
	}
	if err := mw.Close(); err != nil {
		return nil, "", fmt.Errorf("close multipart: %w", err)
	}
	return &buf, "multipart/related; boundary=" + mw.Boundary(), nil
}

func writePart(mw *multipart.Writer, hdr textproto.MIMEHeader, data []byte) error {
	w, err := mw.CreatePart(hdr)
	if err != nil {
		return fmt.Errorf("create multipart part: %w", err)
	}
	if _, err := w.Write(data); err != nil {
		return fmt.Errorf("write multipart part: %w", err)
	}
	return nil
}

// do performs one request and decodes a JSON response into out. 401 maps to
// ErrAccessRevoked, 404 to errNotFound and 403 storageQuotaExceeded to ErrStorageFull; other non-2xx carry only the status.
// Each call is traced at Debug with op, status and duration (never URL or body).
func (s *Service) do(ctx context.Context, op string, httpc *http.Client, method, u, contentType string, body io.Reader, out any) error {
	start := time.Now()
	status, err := s.roundTrip(ctx, httpc, method, u, contentType, body, out)
	attrs := []any{"op", op, "http_status", status, "duration_ms", time.Since(start).Milliseconds()}
	if err != nil {
		attrs = append(attrs, "err", err)
	}
	s.log.DebugContext(ctx, "drive api", attrs...)
	return err
}

// roundTrip runs the request and returns the HTTP status (0 if none was received).
func (s *Service) roundTrip(ctx context.Context, httpc *http.Client, method, u, contentType string, body io.Reader, out any) (int, error) {
	req, err := http.NewRequestWithContext(ctx, method, u, body)
	if err != nil {
		return 0, fmt.Errorf("build request: %w", err)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := httpc.Do(req)
	if lost := accessErr(err); lost != nil {
		return 0, lost // no token to send it with, so it was not carried out
	}
	if err != nil {
		// The request URL carries folder ids and the file name (q=...); redact it
		// before the error travels up to a logger.
		var ue *url.Error
		if errors.As(err, &ue) {
			ue.URL = "<redacted>"
		}
		return 0, fmt.Errorf("send request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	switch {
	case resp.StatusCode == http.StatusUnauthorized:
		return resp.StatusCode, ErrAccessRevoked
	case resp.StatusCode == http.StatusNotFound:
		return resp.StatusCode, errNotFound
	case resp.StatusCode < 200 || resp.StatusCode > 299:
		// Read a bounded part so the connection can be reused; the body is not
		// put into the error because it may carry file metadata.
		body, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrBody))
		if resp.StatusCode == http.StatusForbidden && isStorageQuota(body) {
			return resp.StatusCode, ErrStorageFull
		}
		return resp.StatusCode, statusError(resp.StatusCode)
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return resp.StatusCode, fmt.Errorf("decode response: %w", err)
	}
	return resp.StatusCode, nil
}

// isStorageQuota reports whether a 403 body says the user's storage is full:
// {"error":{"errors":[{"reason":"storageQuotaExceeded"}]}}. A body that is not
// that JSON falls back to a substring match.
func isStorageQuota(body []byte) bool {
	var e struct {
		Error struct {
			Errors []struct {
				Reason string `json:"reason"`
			} `json:"errors"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &e); err != nil {
		return bytes.Contains(body, []byte(storageQuotaReason))
	}
	for _, x := range e.Error.Errors {
		if x.Reason == storageQuotaReason {
			return true
		}
	}
	return false
}

// storageQuotaReason is the error reason Drive gives when the user's storage is full.
const storageQuotaReason = "storageQuotaExceeded"

// escapeQuery escapes a literal for use inside single quotes in a Drive query.
func escapeQuery(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	return strings.ReplaceAll(s, `'`, `\'`)
}
