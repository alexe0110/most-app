package yadisk

import (
	"crypto/md5"
	"encoding/hex"
	"errors"
	"strings"
)

// ErrManual reports a terminal outcome requiring the user to inspect the Disk.
var ErrManual = errors.New("yadisk: manual recovery required")

// ErrIndependentCopy means Disk acknowledged creation without establishing a link.
var ErrIndependentCopy = errors.New("yadisk: independent copy created")

const (
	errUnverified  = ownershipError("yadisk: identity unverified")
	errConflicting = ownershipError("yadisk: conflicting metadata")
	errAmbiguous   = ownershipError("yadisk: multiple marked candidates")
	errMutation    = ownershipError("yadisk: operation cannot bind to the verified object")
)

type ownershipError string

func (e ownershipError) Error() string { return string(e) }
func (e ownershipError) Unwrap() error { return ErrManual }

const ownershipFields = "name,type,custom_properties,md5,size"

type content struct {
	md5  string
	size int64
}

func contentOf(data []byte) content {
	sum := md5.Sum(data)
	return content{md5: hex.EncodeToString(sum[:]), size: int64(len(data))}
}

// own uses metadata from the active user's connection. The path locates the
// resource, and its checksum is evidence about bytes only.
func (r resource) own(docID string, want *content) error {
	if r.Type == "dir" || (r.docID() != "" && r.docID() != docID) {
		return errConflicting
	}
	if r.Type != "file" || docID == "" || r.docID() == "" {
		return errUnverified
	}
	if want != nil {
		if r.MD5 == "" || r.Size == nil || *r.Size < 0 {
			return errUnverified
		}
		if r.MD5 != want.md5 || *r.Size != want.size {
			return errConflicting
		}
	}
	return nil
}

func validSegment(s string) bool {
	return s != "" && s != "." && s != ".." && !strings.ContainsAny(s, "/\\\x00")
}

func locatorName(locator string) (string, bool) {
	rel, ok := strings.CutPrefix(locator, appRoot)
	dir, name, file := strings.Cut(rel, "/")
	return name, ok && file && validSegment(dir) && validSegment(name)
}
