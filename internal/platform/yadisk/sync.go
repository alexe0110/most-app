package yadisk

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
)

// Placement is where a file belongs: "app:/<FolderName>/<Name>".
type Placement struct {
	FolderName string // category folder name in the app folder
	Name       string // desired file name
	// DocID is the document the file belongs to; it lets Place find a file an
	// interrupted earlier Place already moved. Empty disables that lookup.
	DocID string
}

// Place moves the file at path into "app:/<FolderName>" under the name, adding
// " (n)" if another file there has the name, and returns the new path. A file
// already at the target path is left alone. If the source is gone, a file at a
// target candidate marked with DocID is taken as already moved: a crash between
// the move and saving the new path leaves the caller with the old one.
func (s *Service) Place(ctx context.Context, userID, path string, to Placement) (string, error) {
	token, err := s.token(ctx, userID)
	if err != nil {
		return "", err
	}
	if path == filePath(to.FolderName, to.Name) {
		if _, err := s.meta(ctx, token, path, "name"); err != nil {
			return "", fileErr("yadisk get file", err)
		}
		return path, nil
	}
	// A 404 on move is taken as the source or the target folder missing; the
	// folder is recreated and the move tried once more before the source counts
	// as gone. TODO(#73): the API may answer 409 for a missing target folder as
	// well; unconfirmed, so a 409 is still read as a taken name.
	for range 2 {
		if err := s.ensureFolder(ctx, token, to.FolderName); err != nil {
			return "", err
		}
		p, err := s.moveFree(ctx, token, path, to)
		if err == nil {
			return p, nil
		}
		if !errors.Is(err, errNotFound) {
			return "", fmt.Errorf("yadisk move: %w", err)
		}
	}
	return s.findMoved(ctx, token, to)
}

// moveFree moves the file to "name", then "name (n)" while the name is taken (409).
func (s *Service) moveFree(ctx context.Context, token, from string, to Placement) (string, error) {
	for n := range maxNameTries {
		p := filePath(to.FolderName, nameVariant(to.Name, n))
		if p == from {
			// Already under this variant (an earlier name is taken): moving
			// onto itself would answer 409 and push the file to the next "(n)".
			if _, err := s.meta(ctx, token, p, "name"); err != nil {
				return "", err
			}
			return p, nil
		}
		// No force_async: a file move is synchronous (201); a 202 means the
		// file is not in place yet, so it is retried rather than trusted.
		v := url.Values{"from": {from}, "path": {p}, "overwrite": {"false"}}
		status, err := s.do(ctx, request{op: "resource.move", method: http.MethodPost, token: token, url: s.resourceURL("/move", v)})
		switch {
		case errors.Is(err, errConflict):
			continue
		case err != nil:
			return "", err
		case status == http.StatusAccepted:
			return "", errors.New("move accepted asynchronously")
		}
		return p, nil
	}
	return "", errors.New("no free file name")
}

// findMoved looks for the document's file at the target candidates "name",
// "name (n)" in order. The move took the first free candidate, so the walk
// stops at the first missing one.
func (s *Service) findMoved(ctx context.Context, token string, to Placement) (string, error) {
	if to.DocID == "" {
		return "", ErrFileNotFound
	}
	for n := range maxNameTries {
		p := filePath(to.FolderName, nameVariant(to.Name, n))
		r, err := s.meta(ctx, token, p, "name,custom_properties")
		if errors.Is(err, errNotFound) {
			break
		}
		if err != nil {
			return "", fmt.Errorf("yadisk find moved file: %w", err)
		}
		if r.docID() == to.DocID {
			return p, nil
		}
	}
	return "", ErrFileNotFound
}

// Exists reports whether the file is still at path: 404 (deleted, trashed or
// moved by the user) is false. Any other failure is an error, so the caller
// does not mistake an outage for a deleted file.
func (s *Service) Exists(ctx context.Context, userID, path string) (bool, error) {
	token, err := s.token(ctx, userID)
	if err != nil {
		return false, err
	}
	_, err = s.meta(ctx, token, path, "name")
	switch {
	case errors.Is(err, errNotFound):
		return false, nil
	case err != nil:
		return false, fmt.Errorf("yadisk check file: %w", err)
	}
	return true, nil
}

// Trash moves the file to the Disk trash (no "permanently", never a hard delete).
func (s *Service) Trash(ctx context.Context, userID, path string) error {
	token, err := s.token(ctx, userID)
	if err != nil {
		return err
	}
	_, err = s.do(ctx, request{
		op: "resource.delete", method: http.MethodDelete, token: token,
		url: s.resourceURL("", url.Values{"path": {path}}),
	})
	if err != nil {
		return fileErr("yadisk trash file", err)
	}
	return nil
}

// Replacement is the new content for a file Replace overwrites.
type Replacement struct {
	MIME string // content type of Data (may be "")
	Data []byte
	// DocID is written to the file's most_doc_id mark after the overwrite (the
	// API docs do not say whether an overwrite keeps custom_properties). It
	// comes from the caller, not the file: a retry after an overwrite that lost
	// the mark must still restore it. Empty leaves the file unmarked.
	DocID string
}

// Replace overwrites the content of the file at path, keeping its path. Only
// the first read can report ErrFileNotFound (the user deleted the file): after
// the upload a 404 or other content means a 202 not on the Disk yet, a plain
// error for a retry. The overwrite is checked before the mark is written.
//
// TODO(#73): a retry inside the 202 window (old file removed, new one not
// landed yet) gets 404 on the first read and reports the file missing. Whether
// the Disk removes the old file before the new one lands is unconfirmed.
func (s *Service) Replace(ctx context.Context, userID, path string, r Replacement) error {
	token, err := s.token(ctx, userID)
	if err != nil {
		return err
	}
	if _, err := s.meta(ctx, token, path, "name"); err != nil {
		return fileErr("yadisk get file", err)
	}
	href, err := s.uploadLink(ctx, token, path, true)
	if err != nil {
		return fmt.Errorf("yadisk replace: %w", writeErr(err))
	}
	if err := s.put(ctx, href, r.MIME, r.Data); err != nil {
		return fmt.Errorf("yadisk replace: %w", writeErr(err))
	}
	if err := s.verify(ctx, token, path, contentOf(r.Data)); err != nil {
		return err
	}
	if r.DocID != "" {
		if err := s.label(ctx, token, path, r.DocID); err != nil {
			return notYetErr("yadisk mark file", err)
		}
	}
	return nil
}
