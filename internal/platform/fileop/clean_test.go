package fileop

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/convert"
)

// inspectFixture reads the metadata of a fixture of platform/convert.
func inspectFixture(t testing.TB, name string) convert.FileInfo {
	t.Helper()
	info, err := Inspect(t.Context(), fixture(t, name))
	require.NoError(t, err)
	return info
}

func TestCleanRefusal(t *testing.T) {
	t.Parallel()
	dirty := []convert.MetaBlock{convert.BlockPDFInfo}
	tests := []struct {
		name string
		info convert.FileInfo
		want error
	}{
		{"metadata found", convert.FileInfo{Type: convert.FilePDF, Blocks: dirty}, nil},
		{"nothing found", convert.FileInfo{Type: convert.FilePDF}, ErrNothingToClean},
		{"user password: nothing could be read, so nothing is called clean", convert.FileInfo{Type: convert.FilePDF, Encrypted: true, NeedsPassword: true}, convert.ErrEncrypted},
		{"owner password", convert.FileInfo{Type: convert.FilePDF, Encrypted: true, Blocks: dirty}, ErrOwnerPassword},
		{"signed", convert.FileInfo{Type: convert.FilePDF, Signed: true, Blocks: dirty}, ErrSigned},
		{"signed, nothing found", convert.FileInfo{Type: convert.FilePDF, Signed: true}, ErrNothingToClean},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			require.ErrorIs(t, CleanRefusal(tt.info), tt.want)
			if tt.want == nil {
				return
			}
			res, _, err := Clean(t.Context(), fixture(t, "word.pdf"), tt.info)
			require.ErrorIs(t, err, tt.want, "Clean refuses it too")
			require.Empty(t, res)
		})
	}
}

func TestCheckCleaned(t *testing.T) {
	t.Parallel()
	field := func(g convert.Group, key string, v any) []convert.GroupFields {
		return []convert.GroupFields{{Group: g, Fields: []convert.Field{{Key: key, Value: v}}}}
	}
	size := func(w, h int) []convert.GroupFields {
		return field(convert.GroupImage, "Image:Size", convert.Dimensions{Width: w, Height: h})
	}
	pages := func(n int64) []convert.GroupFields { return field(convert.GroupDocument, "PDF:Pages", n) }
	photo := convert.FileInfo{Type: convert.FileJPEG, Blocks: []convert.MetaBlock{convert.BlockEXIF}, Groups: size(64, 48)}
	pdf := convert.FileInfo{Type: convert.FilePDF, Blocks: []convert.MetaBlock{convert.BlockPDFInfo}, Groups: pages(4)}
	tests := []struct {
		name   string
		before convert.FileInfo
		after  convert.FileInfo
		want   error
	}{
		{"clean photo of the same size", photo, convert.FileInfo{Type: convert.FileJPEG, Groups: size(64, 48)}, nil},
		{"clean pdf with every page", pdf, convert.FileInfo{Type: convert.FilePDF, Groups: pages(4)}, nil},
		{"nothing to compare: type and blocks decide", convert.FileInfo{Type: convert.FileDOCX, Blocks: []convert.MetaBlock{convert.BlockOfficeProps}},
			convert.FileInfo{Type: convert.FileDOCX}, nil},
		{"another type", photo, convert.FileInfo{Type: convert.FilePNG, Groups: size(64, 48)}, ErrVerifyFailed},
		{"metadata left", photo, convert.FileInfo{Type: convert.FileJPEG, Blocks: []convert.MetaBlock{convert.BlockXMP}, Groups: size(64, 48)}, ErrStillDirty},
		{"picture of another size", photo, convert.FileInfo{Type: convert.FileJPEG, Groups: size(48, 64)}, ErrVerifyFailed},
		{"picture size no longer read", photo, convert.FileInfo{Type: convert.FileJPEG}, ErrVerifyFailed},
		{"a page lost", pdf, convert.FileInfo{Type: convert.FilePDF, Groups: pages(3)}, ErrVerifyFailed},
		{"page count no longer read", pdf, convert.FileInfo{Type: convert.FilePDF}, ErrVerifyFailed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			require.ErrorIs(t, checkCleaned(tt.before, tt.after), tt.want)
		})
	}
}

func TestVerifyCopy(t *testing.T) {
	t.Parallel()
	stripped := func(name string) []byte {
		out, err := convert.Strip(t.Context(), fixture(t, name))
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
		{"copy the reader fails on", "gps.jpg", []byte{0xFF, 0xD8, 0xFF, 0xE1, 0x7F, 0xFF}, ErrVerifyFailed, convert.ErrUnreadable},
		{"copy of no known type", "gps.jpg", []byte("plain text"), ErrVerifyFailed, convert.ErrUnsupportedFormat},
		{"copy still carries metadata", "gps.jpg", fixture(t, "gps.jpg"), ErrStillDirty, nil},
		{"copy with fewer pages", "pdf_ironpdf.pdf", stripped("pdf_scan.pdf"), ErrVerifyFailed, nil},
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

// The failures Strip shares with Inspect stay what they are; any other one is the
// writer's, with the cause kept so a too large copy is still told apart.
func TestStripError(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		err    error
		writer bool // reported as ErrCleanFailed
	}{
		{"timeout", convert.ErrTimeout, false},
		{"encrypted", convert.ErrEncrypted, false},
		{"file too large", convert.ErrFileTooLarge, false},
		{"too many pages", convert.ErrPDFTooManyPages, false},
		{"copy too large", convert.ErrOutputTooLarge, true},
		{"unreadable", convert.ErrUnreadable, true},
		{"anything else", errors.New("boom"), true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := stripError(tt.err)

			require.ErrorIs(t, got, tt.err)
			require.Equal(t, tt.writer, errors.Is(got, ErrCleanFailed))
		})
	}
}

func TestClean(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name          string // fixture
		pages         int
		width, height int
	}{
		{"gps.jpg", 0, 64, 48},
		{"exif.webp", 0, 1, 1},
		{"gps.heic", 0, 0, 0}, // the size of a HEIC is not read from its header
		{"word.pdf", 1, 0, 0},
		{"pdf_ironpdf.pdf", 4, 0, 0},
		{"author.docx", 0, 0, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			before := inspectFixture(t, tt.name)

			res, after, err := Clean(t.Context(), fixture(t, tt.name), before)

			require.NoError(t, err)
			require.True(t, after.Clean())
			require.Equal(t, before.Type, after.Type)
			reread, err := Inspect(t.Context(), res.Data)
			require.NoError(t, err)
			require.Equal(t, after, reread, "the check describes the returned copy")
			require.Equal(t, []int{tt.pages, tt.width, tt.height}, []int{res.Pages, res.Width, res.Height})
		})
	}
}

func TestClean_errors(t *testing.T) {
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
		{"writer fails on what the reader took", t.Context(), []byte{0xFF, 0xD8, 0xFF, 0xE1, 0x00, 0x08, 'E'}, ErrCleanFailed},
		{"a timeout stays a timeout", cancelled, fixture(t, "gps.jpg"), convert.ErrTimeout},
		{"too large", t.Context(), make([]byte, convert.MaxInputBytes+1), convert.ErrFileTooLarge},
		{"the copy is another file", t.Context(), fixture(t, "text.png"), ErrVerifyFailed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			res, after, err := Clean(tt.ctx, tt.data, before)

			require.ErrorIs(t, err, tt.want)
			require.Equal(t, errors.Is(tt.want, ErrCleanFailed), errors.Is(err, ErrCleanFailed), "only a failure of the writer is called one")
			require.Empty(t, res, "nothing to send")
			require.Empty(t, after)
		})
	}
}
