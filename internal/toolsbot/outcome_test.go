package toolsbot_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/admission"
	"github.com/alexe0110/most-app/internal/toolsbot"
)

func TestOutcomeOf(t *testing.T) {
	tests := []struct {
		err  error
		want toolsbot.Outcome
	}{
		{nil, toolsbot.OutcomeDone},
		{toolsbot.ErrFileTooLarge, toolsbot.OutcomeTooLarge},
		{toolsbot.ErrImageTooLarge, toolsbot.OutcomeTooLarge},
		{toolsbot.ErrResultTooLarge, toolsbot.OutcomeTooLarge},
		{toolsbot.ErrUnsupported, toolsbot.OutcomeUnsupported},
		{toolsbot.ErrNoGain, toolsbot.OutcomeNoGain},
		{toolsbot.ErrUnreadable, toolsbot.OutcomeUnreadable},
		{toolsbot.ErrTooManyPages, toolsbot.OutcomeTooManyPages},
		{toolsbot.ErrNothingToClean, toolsbot.OutcomeNothingToClean},
		{toolsbot.ErrEncrypted, toolsbot.OutcomeEncrypted},
		{toolsbot.ErrOwnerPassword, toolsbot.OutcomeEncrypted},
		{toolsbot.ErrRestricted, toolsbot.OutcomeEncrypted},
		{toolsbot.ErrSigned, toolsbot.OutcomeSigned},
		{toolsbot.ErrCleanFailed, toolsbot.OutcomeCleanFailed},
		{toolsbot.ErrStillDirty, toolsbot.OutcomeStillDirty},
		{toolsbot.ErrVerifyFailed, toolsbot.OutcomeVerifyFailed},
		{admission.ErrBusy, toolsbot.OutcomeBusy},
		{admission.ErrUserBusy, toolsbot.OutcomeBusy},
		{&admission.RateError{}, toolsbot.OutcomeRate},
		{toolsbot.ErrTimeout, toolsbot.OutcomeTimeout},
		{toolsbot.ErrDownload, toolsbot.OutcomeDownloadFailed},
		{fmt.Errorf("%w: %w", toolsbot.ErrCanceled, toolsbot.ErrDownload), toolsbot.OutcomeCanceled},
		{toolsbot.ErrNotSent, toolsbot.OutcomeNotSent},
		{toolsbot.ErrDeliveryUnknown, toolsbot.OutcomeDeliveryUnknown},
		{toolsbot.ErrNotAllowed, toolsbot.OutcomeFailed},
		{errors.New("anything else"), toolsbot.OutcomeFailed},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprint(tt.err), func(t *testing.T) { require.Equal(t, tt.want, toolsbot.OutcomeOf(tt.err)) })
	}
}
