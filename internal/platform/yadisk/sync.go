package yadisk

import (
	"context"
	"errors"
	"fmt"
)

// Placement describes the expected folder, name and logical document identity.
type Placement struct {
	FolderName string
	Name       string
	DocID      string
}

// Place confirms the file is already in the requested place. The move API
// takes a source path and cannot bind the write to the resource just checked.
func (s *Service) Place(ctx context.Context, userID, locator string, to Placement) (string, error) {
	return s.placement(ctx, userID, locator, to, nil)
}

func placedName(folder, name, locator string) bool {
	for n := range maxNameTries {
		if filePath(folder, nameVariant(name, n)) == locator {
			return true
		}
	}
	return false
}

// Exists checks the stored locator without adopting a different one.
func (s *Service) Exists(ctx context.Context, userID, locator string, to Placement) (bool, error) {
	err := s.check(ctx, userID, locator, to.DocID, nil)
	if errors.Is(err, ErrFileNotFound) {
		return false, nil
	}
	if err == nil && !placedName(to.FolderName, to.Name, locator) {
		return false, errMutation
	}
	return err == nil, err
}

// Trash checks whether a remote copy is absent; path and MD5 alone cannot
// safely identify the file in a later DELETE request.
func (s *Service) Trash(ctx context.Context, userID, locator, docID string) error {
	if err := s.check(ctx, userID, locator, docID, nil); err != nil {
		return err
	}
	return errMutation
}

// Replacement describes the expected identity and desired bytes of a file.
type Replacement struct {
	Placement
	Data []byte
}

// Replace returns the locator verified against the desired placement and bytes. A path overwrite could target a different
// object after the verification, so a real change requires manual recovery.
func (s *Service) Replace(ctx context.Context, userID, locator string, r Replacement) (string, error) {
	want := contentOf(r.Data)
	return s.placement(ctx, userID, locator, r.Placement, &want)
}

func (s *Service) placement(ctx context.Context, userID, locator string, to Placement, want *content) (string, error) {
	if _, ok := locatorName(locator); !ok || !validSegment(to.FolderName) || !validSegment(to.Name) || to.DocID == "" {
		return "", errUnverified
	}
	sess, err := s.session(ctx, userID)
	if err != nil {
		return "", err
	}
	err = s.checkWithToken(ctx, sess, locator, to.DocID, want)
	switch {
	case errors.Is(err, ErrFileNotFound):
		locator, err = s.findPrevious(ctx, sess, to, want, false)
	case err != nil:
		return "", err
	}
	if err != nil {
		return "", err
	}
	if !placedName(to.FolderName, to.Name, locator) {
		return "", errMutation
	}
	return locator, nil
}

func (s *Service) check(ctx context.Context, userID, locator, docID string, want *content) error {
	if _, ok := locatorName(locator); !ok || docID == "" {
		return errUnverified
	}
	sess, err := s.session(ctx, userID)
	if err != nil {
		return err
	}
	return s.checkWithToken(ctx, sess, locator, docID, want)
}

func (s *Service) checkWithToken(ctx context.Context, sess *session, locator, docID string, want *content) error {
	name, ok := locatorName(locator)
	if !ok || docID == "" {
		return errUnverified
	}
	r, err := s.meta(ctx, sess, locator, ownershipFields)
	if err != nil {
		return fileErr("yadisk read ownership", err)
	}
	if r.Name != name {
		return fmt.Errorf("yadisk locator differs from metadata: %w", errUnverified)
	}
	return r.own(docID, want)
}
