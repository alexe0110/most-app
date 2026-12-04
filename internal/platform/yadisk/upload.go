package yadisk

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
)

const (
	listLimit = 100
	// maxListPages caps the folder scan so a misbehaving offset cannot loop forever.
	maxListPages = 100
	listFields   = "_embedded.items.name,_embedded.items.md5,_embedded.items.size," +
		"_embedded.items.custom_properties"
	verifyFields = "name,md5,size"
)

// Upload is a file to put into "app:/<FolderName>".
type Upload struct {
	FolderName string // category folder name in the app folder (e.g. "Паспорт и ID")
	Name       string // desired file name
	MIME       string // content type of Data (may be "")
	Data       []byte
	DocID      string // stable document id, written to custom_properties for idempotent re-upload
}

// File is an uploaded Disk file.
type File struct {
	ID string // the remote id: "app:/<FolderName>/<name>"
}

// Upload stores the file in the user's category folder and returns its path. A
// file a previous attempt left there (marked with DocID, or unmarked with the
// same content) is reused instead of uploading "name (1)". The upload is checked
// against the Disk before it counts and before it is marked: a 202 ("accepted,
// not yet on the Disk") that is not there yet, or other content, comes back as
// a plain error for the queue to retry, and a file with other content is never
// marked as the document's.
func (s *Service) Upload(ctx context.Context, userID string, up Upload) (File, error) {
	token, err := s.token(ctx, userID)
	if err != nil {
		return File{}, err
	}
	if err := s.ensureFolder(ctx, token, up.FolderName); err != nil {
		return File{}, err
	}
	want := contentOf(up.Data)

	if up.DocID != "" {
		p, found, err := s.findPrevious(ctx, token, up, want)
		if err != nil {
			return File{}, fmt.Errorf("find uploaded file: %w", err)
		}
		if found {
			return File{ID: p}, nil
		}
	}

	p, err := s.uploadNew(ctx, token, up)
	if err != nil {
		return File{}, err
	}
	if err := s.verify(ctx, token, p, want); err != nil {
		return File{}, err
	}
	if up.DocID != "" {
		if err := s.label(ctx, token, p, up.DocID); err != nil {
			return File{}, notYetErr("yadisk mark file", err)
		}
	}
	return File{ID: p}, nil
}

// content identifies file bytes the way the Disk reports them.
type content struct {
	md5  string
	size int64
}

// contentOf computes what the Disk reports for data. md5 because that is what
// the Disk gives; it matches content, not secrets.
func contentOf(data []byte) content {
	sum := md5.Sum(data)
	return content{md5: hex.EncodeToString(sum[:]), size: int64(len(data))}
}

func (r resource) content() content { return content{md5: r.MD5, size: r.Size} }

// findPrevious scans the category folder for the document's file: marked with
// DocID, or else unmarked with the same content (an attempt that died before
// the mark), which it marks now. A file marked for another document is never
// taken. A file marked with DocID but holding other content is a plain error
// for a retry: uploading again would leave two files for one document.
func (s *Service) findPrevious(ctx context.Context, token string, up Upload, want content) (string, bool, error) {
	var unmarked string
	for page := 0; ; page++ {
		if page == maxListPages {
			return "", false, errors.New("yadisk list folder: too many pages")
		}
		items, last, err := s.listPage(ctx, token, up.FolderName, page*listLimit)
		if err != nil {
			return "", false, err
		}
		for _, it := range items {
			switch it.docID() {
			case up.DocID:
				if it.content() != want {
					return "", false, errors.New("yadisk marked file: content mismatch")
				}
				return filePath(up.FolderName, it.Name), true, nil
			case "":
				if unmarked == "" && it.content() == want {
					unmarked = filePath(up.FolderName, it.Name)
				}
			}
		}
		if last {
			break
		}
	}
	if unmarked == "" {
		return "", false, nil
	}
	if err := s.label(ctx, token, unmarked, up.DocID); err != nil {
		return "", false, fmt.Errorf("yadisk mark file: %w", err)
	}
	return unmarked, true, nil
}

// listPage reads one page of the folder listing; last reports the final page:
// only a page shorter than the limit proves it, the reported total is not trusted.
func (s *Service) listPage(ctx context.Context, token, folder string, offset int) ([]resource, bool, error) {
	var out struct {
		Embedded struct {
			Items []resource `json:"items"`
		} `json:"_embedded"`
	}
	v := url.Values{
		"path":   {folderPath(folder)},
		"fields": {listFields},
		"limit":  {strconv.Itoa(listLimit)},
		"offset": {strconv.Itoa(offset)},
	}
	_, err := s.do(ctx, request{op: "folder.list", method: http.MethodGet, token: token, url: s.resourceURL("", v), out: &out})
	if err != nil {
		return nil, false, fmt.Errorf("yadisk list folder: %w", err)
	}
	items := out.Embedded.Items
	return items, len(items) < listLimit, nil
}

// uploadNew picks a free name and uploads the bytes under it. A 404 on the
// upload link is taken as the folder vanishing after ensureFolder: recreate it
// once. TODO(#73): the API may answer 409 for a missing parent folder as well;
// unconfirmed, so a 409 is still read as a taken name.
func (s *Service) uploadNew(ctx context.Context, token string, up Upload) (string, error) {
	p, err := s.uploadFree(ctx, token, up)
	if errors.Is(err, errNotFound) {
		if err := s.ensureFolder(ctx, token, up.FolderName); err != nil {
			return "", err
		}
		p, err = s.uploadFree(ctx, token, up)
	}
	if err != nil {
		return "", fmt.Errorf("yadisk upload: %w", writeErr(err))
	}
	return p, nil
}

// uploadFree asks for an upload link under "name", then "name (n)" while the
// name is taken (409), and puts the bytes there.
func (s *Service) uploadFree(ctx context.Context, token string, up Upload) (string, error) {
	for n := range maxNameTries {
		p := filePath(up.FolderName, nameVariant(up.Name, n))
		href, err := s.uploadLink(ctx, token, p, false)
		if errors.Is(err, errConflict) {
			continue
		}
		if err != nil {
			return "", err
		}
		if err := s.put(ctx, href, up.MIME, up.Data); err != nil {
			return "", err
		}
		return p, nil
	}
	return "", errors.New("no free file name")
}

// uploadLink asks for a pre-signed upload URL for the path.
func (s *Service) uploadLink(ctx context.Context, token, p string, overwrite bool) (string, error) {
	var out struct {
		Href string `json:"href"`
	}
	v := url.Values{"path": {p}, "overwrite": {strconv.FormatBool(overwrite)}}
	_, err := s.do(ctx, request{op: "upload.link", method: http.MethodGet, token: token, url: s.resourceURL("/upload", v), out: &out})
	if err != nil {
		return "", err
	}
	if out.Href == "" {
		return "", errors.New("empty upload link")
	}
	return out.Href, nil
}

// put sends the bytes to the upload link. The link is pre-signed, so it goes
// without the token. 201 is stored, 202 is accepted but may not be on the Disk
// yet: the caller's next request finds out.
func (s *Service) put(ctx context.Context, href, mime string, data []byte) error {
	_, err := s.do(ctx, request{op: "upload.put", method: http.MethodPut, url: href, contentType: mime, body: bytes.NewReader(data)})
	return err
}

// label writes the most_doc_id mark into the file's custom_properties.
func (s *Service) label(ctx context.Context, token, p, docID string) error {
	body, err := json.Marshal(map[string]any{"custom_properties": map[string]string{docIDProperty: docID}})
	if err != nil {
		return fmt.Errorf("encode properties: %w", err)
	}
	_, err = s.do(ctx, request{
		op: "resource.patch", method: http.MethodPatch, token: token,
		url:         s.resourceURL("", url.Values{"path": {p}, "fields": {"name"}}),
		contentType: "application/json", body: bytes.NewReader(body),
	})
	return err
}

// verify checks that the uploaded file is on the Disk with the expected content.
func (s *Service) verify(ctx context.Context, token, p string, want content) error {
	got, err := s.meta(ctx, token, p, verifyFields)
	if err != nil {
		return notYetErr("yadisk check upload", err)
	}
	if got.MD5 != want.md5 || got.Size != want.size {
		return errors.New("yadisk check upload: content mismatch")
	}
	return nil
}

// notYetErr keeps a 404 right after an upload a plain, retryable error: after a
// 202 the file may not have reached the Disk yet, so it is neither missing
// (ErrFileNotFound) nor stored.
func notYetErr(msg string, err error) error {
	if errors.Is(err, errNotFound) {
		return fmt.Errorf("%s: file not on the disk yet", msg)
	}
	return fmt.Errorf("%s: %w", msg, err)
}
