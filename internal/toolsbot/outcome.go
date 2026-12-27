package toolsbot

import (
	"errors"

	"github.com/alexe0110/most-app/internal/platform/admission"
)

// Outcome is how an operation ended: a fixed word for the log.
type Outcome string

// The outcomes of an operation.
const (
	OutcomeDone            Outcome = "done"
	OutcomeTooLarge        Outcome = "too_large" // the files, the picture or the result
	OutcomeUnsupported     Outcome = "unsupported"
	OutcomeUnreadable      Outcome = "unreadable"
	OutcomeTooManyPages    Outcome = "too_many_pages"
	OutcomeNoGain          Outcome = "no_gain"
	OutcomeNothingToClean  Outcome = "nothing_to_clean"
	OutcomeEncrypted       Outcome = "encrypted" // by a password of the user or of the owner
	OutcomeSigned          Outcome = "signed"
	OutcomeCleanFailed     Outcome = "clean_failed"
	OutcomeStillDirty      Outcome = "still_dirty"
	OutcomeVerifyFailed    Outcome = "verify_failed"
	OutcomeBusy            Outcome = "busy" // the process or this user
	OutcomeRate            Outcome = "rate"
	OutcomeCanceled        Outcome = "canceled"
	OutcomeTimeout         Outcome = "timeout"
	OutcomeDownloadFailed  Outcome = "download_failed"
	OutcomeNotSent         Outcome = "not_sent"
	OutcomeDeliveryUnknown Outcome = "delivery_unknown"
	OutcomeFailed          Outcome = "failed"
)

// OutcomeOf names the outcome behind the error of an operation, nil for done.
func OutcomeOf(err error) Outcome {
	switch {
	case err == nil:
		return OutcomeDone
	// How far the operation got decides: a file that may have arrived is not
	// just canceled, and a canceled download has not failed.
	case errors.Is(err, ErrDeliveryUnknown):
		return OutcomeDeliveryUnknown
	case errors.Is(err, ErrNotSent):
		return OutcomeNotSent
	case errors.Is(err, ErrCanceled):
		return OutcomeCanceled
	case errors.Is(err, ErrTimeout):
		return OutcomeTimeout
	case errors.Is(err, admission.ErrRate):
		return OutcomeRate
	case admission.Rejected(err):
		return OutcomeBusy
	case errors.Is(err, ErrFileTooLarge), errors.Is(err, ErrImageTooLarge), errors.Is(err, ErrResultTooLarge):
		return OutcomeTooLarge
	case errors.Is(err, ErrDownload):
		return OutcomeDownloadFailed
	case errors.Is(err, ErrUnsupported):
		return OutcomeUnsupported
	case errors.Is(err, ErrNoGain):
		return OutcomeNoGain
	}
	return documentOutcome(err)
}

// documentOutcome is OutcomeOf for what only PDFs and metadata can end with.
func documentOutcome(err error) Outcome {
	switch {
	case errors.Is(err, ErrUnreadable):
		return OutcomeUnreadable
	case errors.Is(err, ErrTooManyPages):
		return OutcomeTooManyPages
	case errors.Is(err, ErrNothingToClean):
		return OutcomeNothingToClean
	case errors.Is(err, ErrEncrypted), errors.Is(err, ErrOwnerPassword), errors.Is(err, ErrRestricted):
		return OutcomeEncrypted
	case errors.Is(err, ErrSigned):
		return OutcomeSigned
	case errors.Is(err, ErrCleanFailed):
		return OutcomeCleanFailed
	case errors.Is(err, ErrStillDirty):
		return OutcomeStillDirty
	case errors.Is(err, ErrVerifyFailed):
		return OutcomeVerifyFailed
	}
	return OutcomeFailed
}
