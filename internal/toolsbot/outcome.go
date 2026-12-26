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
	OutcomeNoGain          Outcome = "no_gain"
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
	return OutcomeFailed
}
