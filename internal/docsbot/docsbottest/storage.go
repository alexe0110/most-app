package docsbottest

import (
	"context"
	"errors"
	"time"

	"github.com/alexe0110/most-app/internal/docsbot"
)

// FakeStorage reports a configurable connection state and upload outcome. The
// zero value is "not connected", like the production stub. A pointer or slice
// field, when set, records what the code under test did.
type FakeStorage struct {
	// IsConnected makes the connection to this cloud active when it is the
	// chosen one: FakeRepo.CloudBinding reads it, as production reads the
	// integration row.
	IsConnected bool
	UploadFile  docsbot.RemoteFile
	UploadErr   error
	Uploads     *int  // counts Upload calls when set
	RevokeErr   error // returned by Revoke
	Revoked     *bool // set to true on Revoke when provided

	DisconnectErr error // returned by Disconnect
	Disconnected  *bool // set to true on Disconnect when provided

	// Cloud sync calls are appended to Calls as "op:[docID:]remoteID[:arg]" when set; the
	// matching *Err is returned by that op.
	Calls      *[]string
	PlaceID    string // id Place returns; empty returns the same remote id, as on Google Drive
	PlaceNoID  bool   // Place returns an empty id (a broken adapter)
	PlaceErr   error
	TrashErr   error
	TrashRefs  *[]docsbot.RemoteRef
	ReplaceErr error
	UploadedAs *string // last Upload name, when set

	// FileExists: ExistsRes is the answer (false, "the file is gone", unless set),
	// ExistsErr the failure; ExistsCalls counts calls and CheckDeadline records the
	// context's remaining time on each call.
	ExistsRes     bool
	ExistsErr     error
	ExistsCalls   *int
	CheckDeadline *time.Duration

	// Owner answers OwnerKey (AccountA unless set) or fails with OwnerErr.
	OwnerKey docsbot.AccountKey
	OwnerErr error
}

func (d FakeStorage) connected() bool { return d.IsConnected }

func (d FakeStorage) Owner(_ context.Context, _ docsbot.UserID, file docsbot.RemoteRef) (docsbot.AccountKey, error) {
	d.record("owner:" + file.RemoteID)
	if d.OwnerErr != nil {
		return "", d.OwnerErr
	}
	if d.OwnerKey == "" {
		return AccountA, nil
	}
	return d.OwnerKey, nil
}

func (d FakeStorage) record(op string) {
	if d.Calls != nil {
		*d.Calls = append(*d.Calls, op)
	}
}

func (d FakeStorage) Place(_ context.Context, _ docsbot.UserID, p docsbot.Placement) (string, error) {
	d.record("place:" + p.DocID + ":" + p.RemoteID + ":" + string(p.Category) + ":" + p.Name)
	if d.PlaceErr != nil || d.PlaceNoID {
		return "", d.PlaceErr
	}
	if d.PlaceID != "" {
		return d.PlaceID, nil
	}
	return p.RemoteID, nil
}

func (d FakeStorage) Trash(_ context.Context, _ docsbot.UserID, file docsbot.RemoteRef) error {
	d.record("trash:" + file.RemoteID)
	if d.TrashRefs != nil {
		*d.TrashRefs = append(*d.TrashRefs, file)
	}
	return d.TrashErr
}

func (d FakeStorage) FileExists(ctx context.Context, _ docsbot.UserID, file docsbot.Placement) (bool, error) {
	d.record("exists:" + file.RemoteID)
	if d.ExistsCalls != nil {
		*d.ExistsCalls++
	}
	if dl, ok := ctx.Deadline(); ok && d.CheckDeadline != nil {
		*d.CheckDeadline = time.Until(dl)
	}
	return d.ExistsRes, d.ExistsErr
}

func (d FakeStorage) Replace(_ context.Context, _ docsbot.UserID, r docsbot.Replacement) (docsbot.ReplacementResult, error) {
	d.record("replace:" + r.DocID + ":" + r.RemoteID)
	return docsbot.ReplacementResult{}, d.ReplaceErr
}

func (d FakeStorage) Upload(ctx context.Context, _ docsbot.UserID, in docsbot.StorageUpload) (docsbot.RemoteFile, error) {
	if b, ok := docsbot.ExpectedBinding(ctx); ok && b.Active && b.Account == "" {
		return docsbot.RemoteFile{}, docsbot.ErrAccountUnknown
	}
	if d.Uploads != nil {
		*d.Uploads++
	}
	if d.UploadedAs != nil {
		*d.UploadedAs = in.Name
	}
	return d.UploadFile, d.UploadErr
}

func (d FakeStorage) Revoke(context.Context, docsbot.UserID) error {
	if d.Revoked != nil {
		*d.Revoked = true
	}
	return d.RevokeErr
}

func (d FakeStorage) Disconnect(context.Context, docsbot.UserID) error {
	if d.Disconnected != nil {
		*d.Disconnected = true
	}
	return d.DisconnectErr
}

// FakeFiles returns a configurable download result.
type FakeFiles struct {
	Data      []byte
	MIME      string
	Err       error
	Downloads *int // counts Download calls when set
}

func (f FakeFiles) Download(context.Context, string) ([]byte, string, error) {
	if f.Downloads != nil {
		*f.Downloads++
	}
	return f.Data, f.MIME, f.Err
}

// FakeAuth returns a fixed consent URL for the connect button.
type FakeAuth struct{}

func (FakeAuth) AuthURL(context.Context, string, string) (string, error) {
	return "https://auth.example/consent", nil
}

// NoFiles is a file source for tests that never download.
type NoFiles struct{}

func (NoFiles) Download(context.Context, string) ([]byte, string, error) {
	return nil, "", errors.New("unexpected download")
}

func (FakeAuth) Cancel(context.Context, string, string, string, string) error { return nil }

// DownloadLimited implements the converter's streamed budget contract for tests.
func (f FakeFiles) DownloadLimited(ctx context.Context, fileID string, limit int) ([]byte, string, error) {
	data, mime, err := f.Download(ctx, fileID)
	if len(data) > limit {
		return nil, "", docsbot.ErrFileTooLarge
	}
	return data, mime, err
}

// DownloadLimited fails if a test unexpectedly downloads.
func (f NoFiles) DownloadLimited(ctx context.Context, fileID string, _ int) ([]byte, string, error) {
	return f.Download(ctx, fileID)
}
