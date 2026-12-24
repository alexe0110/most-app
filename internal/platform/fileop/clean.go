package fileop

import (
	"context"
	"errors"
	"fmt"
	"reflect"

	"github.com/alexe0110/most-app/internal/platform/convert"
)

// Outcomes of cleaning a file that was read fine. Some wrap the engine error that
// caused them, so match these before the convert sentinels.
var (
	// ErrNothingToClean: the inspector found no metadata it knows.
	ErrNothingToClean = errors.New("fileop: nothing to clean")
	// ErrOwnerPassword: a PDF with an owner password alone, which can be read but
	// not rewritten.
	ErrOwnerPassword = errors.New("fileop: encrypted with an owner password")
	// ErrSigned: a PDF with a signature value, which a rewrite would break.
	ErrSigned = errors.New("fileop: signed file")
	// ErrCleanFailed: the writer failed on a file the inspector had read.
	ErrCleanFailed = errors.New("fileop: clean file")
	// ErrStillDirty: the copy still carries metadata the inspector knows.
	ErrStillDirty = errors.New("fileop: metadata left after cleaning")
	// ErrVerifyFailed: the copy does not read back as the same file.
	ErrVerifyFailed = errors.New("fileop: cleaned copy failed the check")
)

// fieldPDFPages is the key of the page count in what Inspect found.
const fieldPDFPages = "PDF:Pages"

// Inspect reads the metadata of a file.
func Inspect(ctx context.Context, data []byte) (convert.FileInfo, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return convert.Inspect(ctx, data)
}

// CleanRefusal says why a file is not cleaned, nil when it can be: without
// metadata the inspector knows there is nothing to remove, an encrypted PDF
// can't be rewritten, and a rewrite would break the signature of a signed one.
func CleanRefusal(info convert.FileInfo) error {
	switch {
	case info.NeedsPassword:
		return convert.ErrEncrypted
	case info.Clean():
		return ErrNothingToClean
	case info.Encrypted:
		return ErrOwnerPassword
	case info.Signed:
		return ErrSigned
	}
	return nil
}

// Clean removes the metadata of a file Inspect has read (before) and checks the
// copy, so nothing is returned that the check did not pass. A file CleanRefusal
// turns down is refused with the same error. Cleaning and the check each get
// their own timeout. The FileInfo is what the check found in the copy.
func Clean(ctx context.Context, data []byte, before convert.FileInfo) (Result, convert.FileInfo, error) {
	if err := CleanRefusal(before); err != nil {
		return Result{}, convert.FileInfo{}, err
	}
	sctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cleaned, err := convert.Strip(sctx, data)
	if err != nil {
		return Result{}, convert.FileInfo{}, stripError(err)
	}
	after, err := verifyCopy(ctx, before, cleaned)
	if err != nil {
		return Result{}, convert.FileInfo{}, err
	}
	res := imageResult(cleaned)
	res.Pages = pdfPageCount(after)
	return res, after, nil
}

// stripError keeps the failures Strip shares with Inspect; any other one is the
// writer failing on a file the reader understood, so it is ErrCleanFailed and
// not a broken file: the original is fine.
func stripError(err error) error {
	switch {
	case errors.Is(err, convert.ErrTimeout), errors.Is(err, convert.ErrEncrypted),
		errors.Is(err, convert.ErrFileTooLarge), errors.Is(err, convert.ErrPDFTooManyPages):
		return err
	}
	return fmt.Errorf("%w: %w", ErrCleanFailed, err)
}

// verifyCopy reads the cleaned copy back and checks it against the original. A
// copy the reader fails on is ErrVerifyFailed: the writer made it, the original
// is not to blame.
func verifyCopy(ctx context.Context, before convert.FileInfo, cleaned []byte) (convert.FileInfo, error) {
	after, err := Inspect(ctx, cleaned)
	if errors.Is(err, convert.ErrTimeout) {
		return convert.FileInfo{}, err
	}
	if err != nil {
		return convert.FileInfo{}, fmt.Errorf("%w: %w", ErrVerifyFailed, err)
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
		return fmt.Errorf("%w: type %s, was %s", ErrVerifyFailed, after.Type, before.Type)
	}
	if !after.Clean() {
		return fmt.Errorf("%w: %v", ErrStillDirty, after.Blocks)
	}
	for _, key := range [...]string{fieldPDFPages, "Image:Size"} {
		was, ok := before.Field(key)
		if !ok {
			continue
		}
		// DeepEqual, as a value may be of a type == panics on.
		if now, ok := after.Field(key); !ok || !reflect.DeepEqual(now.Value, was.Value) {
			return fmt.Errorf("%w: %s changed", ErrVerifyFailed, key)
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
