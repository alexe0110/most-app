package converter

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/convert"
)

func TestCheckCleaned(t *testing.T) {
	t.Parallel()
	size := func(w, h int) convert.GroupFields {
		return group(convert.GroupImage, fld("Image:Size", convert.Dimensions{Width: w, Height: h}))
	}
	pages := func(n int64) convert.GroupFields { return group(convert.GroupDocument, fld("PDF:Pages", n)) }
	photo := convert.FileInfo{Type: convert.FileJPEG, Blocks: []convert.MetaBlock{convert.BlockEXIF},
		Groups: []convert.GroupFields{size(64, 48)}}
	pdf := convert.FileInfo{Type: convert.FilePDF, Blocks: []convert.MetaBlock{convert.BlockPDFInfo},
		Groups: []convert.GroupFields{pages(4)}}
	tests := []struct {
		name   string
		before convert.FileInfo
		after  convert.FileInfo
		want   error
	}{
		{"clean photo of the same size", photo, convert.FileInfo{Type: convert.FileJPEG, Groups: []convert.GroupFields{size(64, 48)}}, nil},
		{"clean pdf with every page", pdf, convert.FileInfo{Type: convert.FilePDF, Groups: []convert.GroupFields{pages(4)}}, nil},
		{"nothing to compare: type and blocks decide", convert.FileInfo{Type: convert.FileDOCX, Blocks: []convert.MetaBlock{convert.BlockOfficeProps}},
			convert.FileInfo{Type: convert.FileDOCX}, nil},
		{"another type", photo, convert.FileInfo{Type: convert.FilePNG, Groups: []convert.GroupFields{size(64, 48)}}, errVerifyFailed},
		{"metadata left", photo, convert.FileInfo{Type: convert.FileJPEG, Blocks: []convert.MetaBlock{convert.BlockXMP},
			Groups: []convert.GroupFields{size(64, 48)}}, errStillDirty},
		{"picture of another size", photo, convert.FileInfo{Type: convert.FileJPEG, Groups: []convert.GroupFields{size(48, 64)}}, errVerifyFailed},
		{"picture size no longer read", photo, convert.FileInfo{Type: convert.FileJPEG}, errVerifyFailed},
		{"a page lost", pdf, convert.FileInfo{Type: convert.FilePDF, Groups: []convert.GroupFields{pages(3)}}, errVerifyFailed},
		{"page count no longer read", pdf, convert.FileInfo{Type: convert.FilePDF}, errVerifyFailed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			err := checkCleaned(tt.before, tt.after)

			if tt.want == nil {
				require.NoError(t, err)
				return
			}
			require.ErrorIs(t, err, tt.want)
		})
	}
}

// inspectFixture reads a fixture of platform/convert.
func inspectFixture(t *testing.T, name string) convert.FileInfo {
	t.Helper()
	info, err := convert.Inspect(t.Context(), convertFixture(t, name))
	require.NoError(t, err)
	return info
}

func TestVerifyCopy(t *testing.T) {
	t.Parallel()
	stripped := func(name string) []byte {
		out, err := convert.Strip(t.Context(), convertFixture(t, name))
		require.NoError(t, err)
		return out
	}
	tests := []struct {
		name   string
		before string // fixture the copy is checked against
		copy   []byte
		want   error
		cause  error
	}{
		{"cleaned copy", "gps.jpg", stripped("gps.jpg"), nil, nil},
		{"copy the reader fails on", "gps.jpg", []byte{0xFF, 0xD8, 0xFF, 0xE1, 0x7F, 0xFF}, errVerifyFailed, convert.ErrUnreadable},
		{"copy of no known type", "gps.jpg", []byte("plain text"), errVerifyFailed, convert.ErrUnsupportedFormat},
		{"copy still carries metadata", "gps.jpg", convertFixture(t, "gps.jpg"), errStillDirty, nil},
		{"copy with fewer pages", "pdf_ironpdf.pdf", stripped("pdf_scan.pdf"), errVerifyFailed, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			after, err := verifyCopy(t.Context(), inspectFixture(t, tt.before), tt.copy)

			if tt.want == nil {
				require.NoError(t, err)
				require.True(t, after.Clean())
				return
			}
			require.ErrorIs(t, err, tt.want)
			if tt.cause != nil {
				require.ErrorIs(t, err, tt.cause, "the cause is kept for the log")
			}
		})
	}
}

func TestCleanCopy(t *testing.T) {
	t.Parallel()
	before := inspectFixture(t, "gps.jpg")
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	tests := []struct {
		name string
		ctx  context.Context
		data []byte
		want error
	}{
		{"cleaned and checked", t.Context(), convertFixture(t, "gps.jpg"), nil},
		{"writer fails on what the reader took", t.Context(), []byte{0xFF, 0xD8, 0xFF, 0xE1, 0x00, 0x08, 'E'}, errCleanFailed},
		{"a timeout stays a timeout", cancelled, convertFixture(t, "gps.jpg"), convert.ErrTimeout},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			cleaned, after, err := cleanCopy(tt.ctx, tt.data, before)

			if tt.want == nil {
				require.NoError(t, err)
				require.True(t, after.Clean())
				require.NotEmpty(t, cleaned)
				return
			}
			require.ErrorIs(t, err, tt.want)
			require.Equal(t, errors.Is(tt.want, errCleanFailed), errors.Is(err, errCleanFailed), "a timeout is not a failure of the writer")
			require.Nil(t, cleaned, "nothing to send")
		})
	}
}
