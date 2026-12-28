package engine

import (
	"errors"

	"github.com/alexe0110/most-app/internal/platform/convert"
	"github.com/alexe0110/most-app/internal/platform/fileop"
	"github.com/alexe0110/most-app/internal/toolsbot"
)

// errUnexpected stands for an error of the engine that domainErr does not know. The
// text of a parser may quote the user's file, and the domain logs what it gets.
var errUnexpected = errors.New("unexpected error of the engine")

// domainErr is the error of the domain for one of the engine, without its text. The
// order matters: an error of fileop may wrap the one of convert that caused it, and a
// copy that came out too large is not a failure of cleaning.
func domainErr(err error) error {
	for _, e := range [...]struct{ engine, domain error }{
		{convert.ErrOutputTooLarge, toolsbot.ErrResultTooLarge},
		{fileop.ErrNoGain, toolsbot.ErrNoGain},
		{fileop.ErrNothingToClean, toolsbot.ErrNothingToClean},
		{fileop.ErrOwnerPassword, toolsbot.ErrOwnerPassword},
		{fileop.ErrSigned, toolsbot.ErrSigned},
		{fileop.ErrCleanFailed, toolsbot.ErrCleanFailed},
		{fileop.ErrStillDirty, toolsbot.ErrStillDirty},
		{fileop.ErrVerifyFailed, toolsbot.ErrVerifyFailed},
		{convert.ErrTimeout, toolsbot.ErrTimeout},
		{convert.ErrUnsupportedFormat, toolsbot.ErrUnsupported},
		{convert.ErrImageTooLarge, toolsbot.ErrImageTooLarge},
		{convert.ErrFileTooLarge, toolsbot.ErrFileTooLarge},
		{convert.ErrPDFTooLarge, toolsbot.ErrFileTooLarge},
		{convert.ErrPDFTooManyPages, toolsbot.ErrTooManyPages},
		{convert.ErrEncrypted, toolsbot.ErrEncrypted},
		{convert.ErrUnreadable, toolsbot.ErrUnreadable},
		{convert.ErrPDFInvalid, toolsbot.ErrUnreadable},
		{convert.ErrPDFRestricted, toolsbot.ErrRestricted},
		{convert.ErrBadPageRange, toolsbot.ErrBadInput},
		{convert.ErrBadRotation, toolsbot.ErrBadInput},
	} {
		if errors.Is(err, e.engine) {
			return e.domain
		}
	}
	return errUnexpected
}
