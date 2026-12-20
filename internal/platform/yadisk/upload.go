package yadisk

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
)

const (
	listLimit = 100
	// maxListPages bounds a scan even when the listing changes on every page.
	maxListPages = 100
	listFields   = "_embedded.items.name,_embedded.items.type,_embedded.items.md5,_embedded.items.size," +
		"_embedded.items.custom_properties,type"
)

// CopiesFolder is the app subfolder for uploads that cannot be linked safely.
const CopiesFolder = "Копии Most"

// IndependentPath is the one attempt locator for a document, independent of
// changes to its name, category or content while an upload is in progress.
func IndependentPath(docID string) string { return filePath(CopiesFolder, docID) }

// Upload is a file to upload to the user's app folder or recover there.
type Upload struct {
	FolderName string // category folder used for creation and recovery
	Name       string
	MIME       string
	Data       []byte
	DocID      string
}

// File is a remote copy confirmed by its explicit document mark and content.
type File struct {
	ID             string
	NeedsPlacement bool
}

// PreparedUpload holds either a verified copy or a one-use upload link. The
// caller must durably reserve the locator before dispatching the PUT.
type PreparedUpload struct {
	File File
	Href string
}

// PrepareUpload recovers a verified legacy copy or chooses a free readable path.
func (s *Service) PrepareUpload(ctx context.Context, userID string, up Upload) (PreparedUpload, error) {
	if !validSegment(up.FolderName) || !validSegment(up.Name) || !validSegment(up.DocID) {
		return PreparedUpload{}, errUnverified
	}
	token, err := s.token(ctx, userID)
	if err != nil {
		return PreparedUpload{}, err
	}
	want := contentOf(up.Data)
	to := Placement{FolderName: up.FolderName, Name: up.Name, DocID: up.DocID}
	locator, err := s.findPrevious(ctx, token, to, &want, true)
	if err == nil {
		return PreparedUpload{File: File{ID: locator, NeedsPlacement: !placedName(to.FolderName, to.Name, locator)}}, nil
	}
	if !errors.Is(err, ErrFileNotFound) {
		return PreparedUpload{}, err
	}
	// A previous version could have written here before its result was saved.
	if err := s.checkWithToken(ctx, token, IndependentPath(up.DocID), up.DocID, &want); !errors.Is(err, ErrFileNotFound) {
		if err == nil {
			err = errMutation
		}
		return PreparedUpload{}, err
	}
	if err := s.ensureFolder(ctx, token, up.FolderName); err != nil {
		return PreparedUpload{}, err
	}
	for n := 0; n < maxNameTries; n++ {
		locator := filePath(up.FolderName, nameVariant(up.Name, n))
		href, err := s.uploadLink(ctx, token, locator)
		if errors.Is(err, errConflict) {
			continue
		}
		if err != nil {
			return PreparedUpload{}, fmt.Errorf("yadisk copy upload link: %w", writeErr(err))
		}
		return PreparedUpload{File: File{ID: locator}, Href: href}, nil
	}
	return PreparedUpload{}, fmt.Errorf("yadisk upload name conflicts: %w", errConflict)
}

// findPrevious examines all pages before trusting a candidate. Recheck it
// directly because a listing is evidence of what was present when it was read.
func (s *Service) findPrevious(ctx context.Context, token string, to Placement, want *content, allowUnmarked bool) (string, error) {
	var candidate resource
	var matchingUnmarked bool
	for page := 0; page < maxListPages; page++ {
		items, last, err := s.listPage(ctx, token, to.FolderName, page*listLimit)
		if err != nil {
			return "", err
		}
		for _, it := range items {
			if it.docID() == to.DocID {
				if candidate.Name != "" {
					return "", errAmbiguous
				}
				if !validSegment(it.Name) {
					return "", errUnverified
				}
				candidate = it
			} else if want != nil && it.docID() == "" && it.Type == "file" && it.MD5 == want.md5 && it.Size != nil && *it.Size == want.size {
				matchingUnmarked = true
			}
		}
		if last {
			return s.verifyPrevious(ctx, token, to, want, candidate, matchingUnmarked && !allowUnmarked)
		}
	}
	return "", fmt.Errorf("yadisk folder scan incomplete: %w", errUnverified)
}

func (s *Service) verifyPrevious(ctx context.Context, token string, to Placement, want *content, candidate resource, matchingUnmarked bool) (string, error) {
	if candidate.Name == "" {
		if matchingUnmarked {
			return "", errUnverified
		}
		return "", ErrFileNotFound
	}
	if err := candidate.own(to.DocID, want); err != nil {
		return "", err
	}
	locator := filePath(to.FolderName, candidate.Name)
	if err := s.checkWithToken(ctx, token, locator, to.DocID, want); err != nil {
		if errors.Is(err, ErrFileNotFound) {
			return "", errUnverified
		}
		return "", err
	}
	return locator, nil
}

func (s *Service) listPage(ctx context.Context, token, folder string, offset int) ([]resource, bool, error) {
	var out struct {
		Type     string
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
		return nil, false, fileErr("yadisk list folder", err)
	}
	if out.Type != "dir" || out.Embedded.Items == nil {
		return nil, false, errUnverified
	}
	items := out.Embedded.Items
	return items, len(items) < listLimit, nil
}

// PutIndependent sends the file using the already prepared URL, without
// fetching another grant or choosing a different destination on failure.
func (s *Service) PutIndependent(ctx context.Context, prepared PreparedUpload, up Upload) error {
	status, err := s.do(ctx, request{
		op: "upload.put", method: http.MethodPut, url: prepared.Href, contentType: up.MIME, body: bytes.NewReader(up.Data),
	})
	switch {
	case err == nil && status == http.StatusCreated:
		return ErrIndependentCopy
	case errors.Is(err, ErrStorageFull):
		return err
	case err != nil:
		return fmt.Errorf("yadisk copy outcome unknown: %w: %w", ErrManual, err)
	default:
		return fmt.Errorf("yadisk copy not confirmed (status %d): %w", status, ErrManual)
	}
}

func (s *Service) uploadLink(ctx context.Context, token, locator string) (string, error) {
	var out struct{ Href string }
	v := url.Values{"path": {locator}, "overwrite": {"false"}}
	_, err := s.do(ctx, request{op: "upload.link", method: http.MethodGet, token: token, url: s.resourceURL("/upload", v), out: &out})
	if err != nil {
		return "", err
	}
	u, err := url.Parse(out.Href)
	if err != nil || u.Host == "" || u.User != nil || (u.Scheme != "https" && s.baseURL == defaultBaseURL) {
		return "", errors.New("yadisk invalid upload link")
	}
	return out.Href, nil
}
