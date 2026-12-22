package converter

import (
	"context"
	"errors"
	"fmt"
	"reflect"

	"github.com/alexe0110/most-app/internal/platform/convert"
)

// fieldPDFPages is the key of the page count in what Inspect found.
const fieldPDFPages = "PDF:Pages"

// cleanCopy removes the metadata of a file Inspect has read (before) and checks
// the copy, so nothing is offered that the check did not pass. Cleaning and
// the check each get their own timeout. The second result is what the check
// found in the copy.
func cleanCopy(ctx context.Context, data []byte, before convert.FileInfo) ([]byte, convert.FileInfo, error) {
	sctx, cancel := context.WithTimeout(ctx, metaTimeout)
	defer cancel()
	cleaned, err := convert.Strip(sctx, data)
	if err != nil {
		return nil, convert.FileInfo{}, stripError(err)
	}
	after, err := verifyCopy(ctx, before, cleaned)
	if err != nil {
		return nil, convert.FileInfo{}, err
	}
	return cleaned, after, nil
}

// stripError keeps the failures Strip shares with Inspect; any other one is the
// writer failing on a file the reader understood, so it is errCleanFailed and
// not «повреждён»: the original is fine.
func stripError(err error) error {
	switch {
	case errors.Is(err, convert.ErrTimeout), errors.Is(err, convert.ErrEncrypted),
		errors.Is(err, convert.ErrFileTooLarge), errors.Is(err, convert.ErrPDFTooManyPages):
		return err
	}
	return fmt.Errorf("%w: %w", errCleanFailed, err)
}

// verifyCopy reads the cleaned copy back under its own timeout and checks it
// against the original. A copy the reader fails on is errVerifyFailed: the
// writer made it, the original is not to blame.
func verifyCopy(ctx context.Context, before convert.FileInfo, cleaned []byte) (convert.FileInfo, error) {
	cctx, cancel := context.WithTimeout(ctx, metaTimeout)
	defer cancel()
	after, err := convert.Inspect(cctx, cleaned)
	if errors.Is(err, convert.ErrTimeout) {
		return convert.FileInfo{}, err
	}
	if err != nil {
		return convert.FileInfo{}, fmt.Errorf("%w: %w", errVerifyFailed, err)
	}
	if err := checkCleaned(before, after); err != nil {
		return convert.FileInfo{}, err
	}
	return after, nil
}

// checkCleaned compares what the reader found in the copy with the original:
// the same type, none of the metadata it knows, and the same page count or
// picture size where the original has one, the sign that the content survived.
func checkCleaned(before, after convert.FileInfo) error {
	if after.Type != before.Type {
		return fmt.Errorf("%w: type %s, was %s", errVerifyFailed, after.Type, before.Type)
	}
	if !after.Clean() {
		return fmt.Errorf("%w: %v", errStillDirty, after.Blocks)
	}
	for _, key := range [...]string{fieldPDFPages, "Image:Size"} {
		was, ok := before.Field(key)
		if !ok {
			continue
		}
		// DeepEqual, as a value may be of a type == panics on.
		if now, ok := after.Field(key); !ok || !reflect.DeepEqual(now.Value, was.Value) {
			return fmt.Errorf("%w: %s changed", errVerifyFailed, key)
		}
	}
	return nil
}

// pdfPageCount is the page count Inspect found, 0 when it found none.
func pdfPageCount(info convert.FileInfo) int {
	f, _ := info.Field(fieldPDFPages)
	n, _ := f.Value.(int64)
	return int(n)
}
