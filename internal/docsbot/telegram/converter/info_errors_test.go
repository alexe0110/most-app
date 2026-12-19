package converter

import (
	"errors"
	"fmt"
	"testing"

	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/convert"
)

func wrapped(err error) error { return fmt.Errorf("operation: %w", err) }

func TestMetaFailure_namesTheClassOfTheError(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		err  error
		want string
	}{
		{"unsupported", wrapped(convert.ErrUnsupportedFormat), "unsupported"},
		{"too large", wrapped(convert.ErrFileTooLarge), "too_large"},
		{"too many pages", wrapped(convert.ErrPDFTooManyPages), "too_many_pages"},
		{"encrypted", wrapped(convert.ErrEncrypted), "encrypted"},
		{"timeout", wrapped(convert.ErrTimeout), "timeout"},
		{"unreadable", wrapped(convert.ErrUnreadable), "unreadable"},
		{"nothing to clean", wrapped(errNothingToClean), "nothing_to_clean"},
		{"owner password", wrapped(errOwnerPassword), "encrypted"},
		{"signed", wrapped(errSigned), "signed"},
		{"clean failed on a readable file", stripError(wrapped(convert.ErrUnreadable)), "clean_failed"},
		{"still dirty", wrapped(errStillDirty), "still_dirty"},
		{"copy unreadable", fmt.Errorf("%w: %w", errVerifyFailed, convert.ErrUnreadable), "verify_failed"},
		{"copy of another type", fmt.Errorf("%w: %w", errVerifyFailed, convert.ErrUnsupportedFormat), "verify_failed"},
		{"anything else", errors.New("boom"), "other"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, tt.want, metaFailure(tt.err))
		})
	}
}

func TestInfoErrorText_mapsEachErrorToItsText(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		err  error
		want string
	}{
		{"download", wrapped(errDownload), textConvertDownloadFailed},
		{"unsupported", wrapped(convert.ErrUnsupportedFormat), textInfoUnsupported},
		{"too large", wrapped(convert.ErrFileTooLarge), infoTooLargeText()},
		{"too many pages", wrapped(convert.ErrPDFTooManyPages), fmt.Sprintf(textPDFTooMany, convert.MaxPDFPages)},
		{"encrypted", wrapped(convert.ErrEncrypted), textInfoEncrypted},
		{"timeout", wrapped(convert.ErrTimeout), textPDFTimeout},
		{"unreadable", wrapped(convert.ErrUnreadable), textInfoUnreadable},
		{"nothing to clean", wrapped(errNothingToClean), textInfoNothingToClean},
		{"owner password", wrapped(errOwnerPassword), textInfoEncryptedOwner},
		{"signed", wrapped(errSigned), textInfoSigned},
		{"clean failed: the original is not called broken", stripError(wrapped(convert.ErrUnreadable)), textInfoCleanFailed},
		{"still dirty", wrapped(errStillDirty), textInfoStillDirty},
		{"copy unreadable: the original is not called broken", fmt.Errorf("%w: %w", errVerifyFailed, convert.ErrUnreadable), textInfoVerifyFailed},
		{"anything else", errors.New("boom"), textInfoUnreadable},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, tt.want, infoErrorText(tt.err))
		})
	}
}

// Only a timeout or a failed download can end differently on another try: every
// other failure gets «← Назад» alone, and none of them the keep buttons.
func TestCleanErrorKeyboard(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		err   error
		retry bool
	}{
		{"timeout", wrapped(convert.ErrTimeout), true},
		{"download", wrapped(errDownload), true},
		{"unreadable", wrapped(convert.ErrUnreadable), false},
		{"unsupported", wrapped(convert.ErrUnsupportedFormat), false},
		{"too large", wrapped(convert.ErrFileTooLarge), false},
		{"encrypted", wrapped(convert.ErrEncrypted), false},
		{"owner password", wrapped(errOwnerPassword), false},
		{"signed", wrapped(errSigned), false},
		{"nothing to clean", wrapped(errNothingToClean), false},
		{"clean failed", stripError(wrapped(convert.ErrUnreadable)), false},
		{"still dirty", wrapped(errStillDirty), false},
		{"verify failed", fmt.Errorf("%w: %w", errVerifyFailed, convert.ErrUnreadable), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			kb := cleanErrorKeyboard("d1", tt.err)

			want := []models.InlineKeyboardButton{{Text: btnInfoBack, CallbackData: cbMenuCancel}}
			if tt.retry {
				want = append([]models.InlineKeyboardButton{{Text: btnClean, CallbackData: convDocCB(convActClean, "d1")}}, want...)
			}
			require.Equal(t, [][]models.InlineKeyboardButton{want}, kb.InlineKeyboard)
		})
	}
}

func TestPDFErrorText_mapsEachErrorToItsText(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		err  error
		want string
	}{
		{"too large", wrapped(convert.ErrPDFTooLarge), pdfTooLargeText()},
		{"too many pages", wrapped(convert.ErrPDFTooManyPages), fmt.Sprintf(textPDFTooMany, convert.MaxPDFPages)},
		{"timeout", wrapped(convert.ErrTimeout), textPDFTimeout},
		{"bad page range", wrapped(convert.ErrBadPageRange), textPDFBadRange},
		{"anything else", errors.New("boom"), textPDFInvalid},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, tt.want, pdfErrorText(tt.err))
		})
	}
}
