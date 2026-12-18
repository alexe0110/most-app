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
	FolderName string // category folder used for recovery of previously marked copies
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

// Upload recovers an existing verified copy, or creates a separate copy which
// the user can manage in the Disk. The create API cannot bind a later metadata
// PATCH to the object created by the PUT.
func (s *Service) Upload(ctx context.Context, userID string, up Upload) (File, error) {
	if !validSegment(up.FolderName) || !validSegment(up.Name) || !validSegment(up.DocID) {
		return File{}, errUnverified
	}
	token, err := s.token(ctx, userID)
	if err != nil {
		return File{}, err
	}
	want := contentOf(up.Data)
	to := Placement{FolderName: up.FolderName, Name: up.Name, DocID: up.DocID}
	locator, err := s.findPrevious(ctx, token, to, &want)
	if err == nil {
		return File{ID: locator, NeedsPlacement: !placedName(to.FolderName, to.Name, locator)}, nil
	}
	if !errors.Is(err, ErrFileNotFound) {
		return File{}, err
	}
	return File{}, s.createIndependent(ctx, token, up, want)
}

// findPrevious examines all pages before trusting a candidate. Recheck it
// directly because a listing is evidence of what was present when it was read.
func (s *Service) findPrevious(ctx context.Context, token string, to Placement, want *content) (string, error) {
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
			return s.verifyPrevious(ctx, token, to, want, candidate, matchingUnmarked)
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

func (s *Service) createIndependent(ctx context.Context, token string, up Upload, want content) error {
	locator := IndependentPath(up.DocID)
	err := s.checkWithToken(ctx, token, locator, up.DocID, &want)
	if err == nil {
		return errMutation
	}
	if !errors.Is(err, ErrFileNotFound) {
		return err
	}
	if err := s.ensureFolder(ctx, token, CopiesFolder); err != nil {
		return err
	}
	href, err := s.uploadLink(ctx, token, locator)
	if err != nil {
		return fmt.Errorf("yadisk copy upload link: %w", writeErr(err))
	}
	status, err := s.do(ctx, request{
		op: "upload.put", method: http.MethodPut, url: href, contentType: up.MIME, body: bytes.NewReader(up.Data),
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
		return "", fmt.Errorf("yadisk invalid upload link: %w", ErrManual)
	}
	return out.Href, nil
}
