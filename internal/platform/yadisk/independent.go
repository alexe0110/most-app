package yadisk

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"
)

// An upload without a clear answer is looked for this many times, this far
// apart: Disk shows a file it has accepted a moment later. The window bounds the
// whole search, slow answers included.
const (
	confirmTries  = 4
	confirmDelay  = time.Second
	confirmWindow = 10 * time.Second
)

// ErrUploadRefused means Disk answered that it did not take the file: nothing
// was stored at the prepared path.
var ErrUploadRefused = errors.New("yadisk: upload refused")

// PutIndependent sends the file using the already prepared URL, without
// fetching another grant or choosing a different destination on failure.
// ErrIndependentCopy means the file is at the prepared path; ErrUploadRefused and
// ErrStorageFull that it is not. After any other error it is not known: only
// ResumeIndependent may continue then.
func (s *Service) PutIndependent(ctx context.Context, userID string, prepared PreparedUpload, up Upload) error {
	status, err := s.put(ctx, prepared.Href, up)
	switch {
	case err == nil:
		return ErrIndependentCopy
	case errors.Is(err, ErrStorageFull):
		return err
	case status >= 400 && status < 500:
		return fmt.Errorf("%w (status %d)", ErrUploadRefused, status)
	}
	return s.confirm(ctx, userID, prepared.File.ID, up, err)
}

// ResumeIndependent continues an upload whose result is not known, at the path
// it reserved and nowhere else. ErrIndependentCopy means the file is there, an
// ErrManual that another file is; after any other error the result of the first
// upload is still not known, whatever happened to this one.
func (s *Service) ResumeIndependent(ctx context.Context, userID, locator string, up Upload) error {
	folder, ok := FolderOf(locator)
	if !ok {
		return errUnverified
	}
	sess, err := s.session(ctx, userID)
	if err != nil {
		return err
	}
	if err := s.reserved(ctx, sess, locator, up); err == nil {
		return ErrIndependentCopy
	} else if !errors.Is(err, ErrFileNotFound) {
		return err
	}
	if err := s.ensureFolder(ctx, sess, folder); err != nil {
		return retryable(err)
	}
	href, err := s.uploadLink(ctx, sess, locator)
	if err != nil {
		if errors.Is(err, errConflict) {
			// The file came between the two requests: see which one it is.
			return s.confirm(ctx, userID, locator, up, err)
		}
		return retryable(fmt.Errorf("yadisk copy upload link: %w", writeErr(err)))
	}
	if _, err := s.put(ctx, href, up); err != nil {
		if errors.Is(err, ErrStorageFull) {
			return err
		}
		return s.confirm(ctx, userID, locator, up, err)
	}
	return ErrIndependentCopy
}

// put sends the file to a signed link. No error means Disk has created it.
func (s *Service) put(ctx context.Context, href string, up Upload) (int, error) {
	status, err := s.do(ctx, request{
		op: "upload.put", method: http.MethodPut, url: href, contentType: up.MIME, body: bytes.NewReader(up.Data),
	})
	if err == nil && status != http.StatusCreated {
		err = fmt.Errorf("not confirmed (status %d)", status)
	}
	return status, err
}

// confirm looks for the file at locator after an upload that ended with cause.
// It returns ErrIndependentCopy once the file is seen there, otherwise cause: the
// absence of the file, or of an answer, proves nothing yet.
func (s *Service) confirm(ctx context.Context, userID, locator string, up Upload, cause error) error {
	look, cancel := context.WithTimeout(ctx, confirmWindow)
	defer cancel()
	for n := range confirmTries {
		if n > 0 {
			select {
			case <-look.Done():
			case <-time.After(s.confirmDelay):
			}
		}
		if look.Err() != nil {
			break
		}
		sess, err := s.session(look, userID)
		if err == nil && s.reserved(look, sess, locator, up) == nil {
			return ErrIndependentCopy
		}
	}
	return retryable(fmt.Errorf("yadisk copy outcome unknown: %w", cause))
}

// reserved reports what is at the path reserved for up: nil for this very file,
// ErrFileNotFound for nothing, errConflicting for anything else. The path was
// free when it was reserved, so a file with the same bytes is as good as ours.
func (s *Service) reserved(ctx context.Context, sess *session, locator string, up Upload) error {
	r, err := s.meta(ctx, sess, locator, ownershipFields)
	if err != nil {
		return retryable(fileErr("yadisk read reserved path", err))
	}
	want := contentOf(up.Data)
	switch {
	case r.Type == "dir":
		return errConflicting
	case r.Type != "file" || r.MD5 == "" || r.Size == nil:
		return errors.New("yadisk reserved path: file not described yet")
	case r.MD5 != want.md5 || *r.Size != want.size:
		return errConflicting
	}
	return nil
}

// retryable drops ErrManual from an error that says nothing about a file on the
// Disk: a refused or garbled request may pass the next time, and there is nothing
// for the user to look at.
func retryable(err error) error {
	var doubt ownershipError
	if errors.As(err, &doubt) || !errors.Is(err, ErrManual) {
		return err
	}
	return errors.New(err.Error())
}
