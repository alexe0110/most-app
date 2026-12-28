package convert_test

import (
	"bytes"
	"context"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/go-pdf/fpdf"
	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/convert"
)

// makePDF builds a PDF of n pages; page i says "page i".
func makePDF(t *testing.T, n int) []byte {
	t.Helper()
	p := fpdf.New("P", "mm", "A4", "")
	p.SetFont("Helvetica", "", 12)
	for i := 1; i <= n; i++ {
		p.AddPage()
		p.Cell(40, 10, "page "+string(rune('0'+i%10)))
	}
	var buf bytes.Buffer
	require.NoError(t, p.Output(&buf))
	return buf.Bytes()
}

func pagesOf(t *testing.T, pdf []byte) int {
	t.Helper()
	n, err := convert.PageCount(t.Context(), pdf)
	require.NoError(t, err)
	return n
}

func TestMergePDF(t *testing.T) {
	out, err := convert.MergePDF(t.Context(), [][]byte{makePDF(t, 2), makePDF(t, 3), makePDF(t, 1)})

	require.NoError(t, err)
	require.Equal(t, 6, pagesOf(t, out.Data))
}

func TestMergePDF_limits(t *testing.T) {
	_, err := convert.MergePDF(t.Context(), nil)
	require.ErrorIs(t, err, convert.ErrPDFInvalid)

	big := make([]byte, convert.MaxInputBytes/2+1)
	_, err = convert.MergePDF(t.Context(), [][]byte{big, big})
	require.ErrorIs(t, err, convert.ErrPDFTooLarge, "the total counts, not each file")

	_, err = convert.MergePDF(t.Context(), [][]byte{makePDF(t, 300), makePDF(t, 300)})
	require.ErrorIs(t, err, convert.ErrPDFTooManyPages, "the result would exceed the page limit")
}

// protectedPDF opens without a password and tells what may be done with it.
func protectedPDF(t *testing.T, permissions model.PermissionFlags, keyLength int) []byte {
	t.Helper()
	conf := model.NewStatelessConfiguration()
	conf.OwnerPW, conf.Permissions = "owner", permissions
	conf.EncryptKeyLength, conf.EncryptUsingAES = keyLength, keyLength > 40
	var out bytes.Buffer
	require.NoError(t, api.Encrypt(t.Context(), bytes.NewReader(makePDF(t, 2)), &out, conf))
	return out.Bytes()
}

// No encrypted PDF can be merged; that its author forbids changes is said only when so.
func TestPDF_permissions(t *testing.T) {
	const none, assemble = model.PermissionsNone, model.PermissionAssembleRev3
	tests := []struct {
		name string
		pdf  []byte
		want error // of a merge
	}{
		{"nothing is allowed", protectedPDF(t, none, 256), convert.ErrPDFRestricted},
		{"printing only", protectedPDF(t, model.PermissionsPrint, 128), convert.ErrPDFRestricted},
		{"changes are allowed", protectedPDF(t, none|model.PermissionModify, 256), convert.ErrPDFInvalid},
		{"assembling is allowed", protectedPDF(t, none|assemble, 256), convert.ErrPDFInvalid},
		{"the bit of assembling means nothing yet", protectedPDF(t, none|assemble, 40), convert.ErrPDFRestricted},
		{"everything is allowed", protectedPDF(t, model.PermissionsAll, 256), convert.ErrPDFInvalid},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, err := convert.MergePDF(t.Context(), [][]byte{makePDF(t, 1), tt.pdf})
			require.ErrorIs(t, err, tt.want)
			require.Empty(t, out)

			turned, err := convert.RotatePDF(t.Context(), tt.pdf, 90)
			require.NoError(t, err)
			require.Equal(t, 2, pagesOf(t, turned.Data))
			picked, err := convert.SelectPages(t.Context(), tt.pdf, "2", true)
			require.NoError(t, err)
			require.Equal(t, 1, pagesOf(t, picked.Data))
		})
	}
}

func TestPDF_signatureLost(t *testing.T) {
	signed, plain := fixture(t, "pdf_active.pdf"), makePDF(t, 1)
	tests := []struct {
		name string
		edit func(ctx context.Context, pdf []byte) (convert.EditedPDF, error)
	}{
		{"rotate", func(ctx context.Context, pdf []byte) (convert.EditedPDF, error) {
			return convert.RotatePDF(ctx, pdf, 90)
		}},
		{"select pages", func(ctx context.Context, pdf []byte) (convert.EditedPDF, error) {
			return convert.SelectPages(ctx, pdf, "1", true)
		}},
		{"merge as the first", func(ctx context.Context, pdf []byte) (convert.EditedPDF, error) {
			return convert.MergePDF(ctx, [][]byte{pdf, plain})
		}},
		{"merge as the last", func(ctx context.Context, pdf []byte) (convert.EditedPDF, error) {
			return convert.MergePDF(ctx, [][]byte{plain, pdf})
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for lost, pdf := range map[bool][]byte{true: signed, false: plain} {
				out, err := tt.edit(t.Context(), pdf)
				require.NoError(t, err)
				require.Equal(t, lost, out.SignatureLost)
			}
		})
	}
}

func TestSelectPages(t *testing.T) {
	tests := []struct {
		name string
		sel  string
		keep bool
		want int
	}{
		{"keep range", "1-2", true, 2},
		{"keep scattered", "1, 3,5", true, 3},
		{"keep duplicates", "2,2,1-2", true, 2},
		{"remove range", "2-3", false, 3},
		{"remove one", "1", false, 4},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, err := convert.SelectPages(t.Context(), makePDF(t, 5), tt.sel, tt.keep)
			require.NoError(t, err)
			require.Equal(t, tt.want, pagesOf(t, out.Data))
		})
	}
}

// The check without the file and the selection itself follow one rule.
func TestCheckPageSelection_agreesWithSelectPages(t *testing.T) {
	tests := []struct {
		name    string
		sel     string
		pages   int
		keep    bool
		wantErr bool
	}{
		{"keep some", "1-2", 3, true, false},
		{"keep all", "1-3", 3, true, false},
		{"keep past the end", "4", 3, true, true},
		{"keep a range past the end", "2-4", 3, true, true},
		{"keep words", "abc", 3, true, true},
		{"keep nothing typed", "", 3, true, true},
		{"remove some", "1,3", 3, false, false},
		{"remove all", "1-3", 3, false, true},
		{"remove all by parts", "3,1-2", 3, false, true},
		{"remove past the end", "4", 3, false, true},
		{"keep the only page", "1", 1, true, false},
		{"remove the only page", "1", 1, false, true},
		{"only spaces", " \n\t ", 3, true, true},
		{"spaces around", " 1 - 2 , 3 ", 3, true, false},
		{"page zero", "0", 3, true, true},
		{"huge page number", "99999999999999999999", 3, true, true},
		{"huge list", strings.Repeat("1,", 2000) + "1", 3, true, false},
		{"last page at the limit", "500", convert.MaxPDFPages, true, false},
		{"past the limit", "501", convert.MaxPDFPages, true, true},
		{"remove all at the limit", "1-500", convert.MaxPDFPages, false, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			checkErr := convert.CheckPageSelection(tt.sel, tt.pages, tt.keep)
			_, selectErr := convert.SelectPages(t.Context(), makePDF(t, tt.pages), tt.sel, tt.keep)
			if tt.wantErr {
				require.ErrorIs(t, checkErr, convert.ErrBadPageRange)
				require.ErrorIs(t, selectErr, convert.ErrBadPageRange)
				return
			}
			require.NoError(t, checkErr)
			require.NoError(t, selectErr)
		})
	}
}

func TestRotatePDF(t *testing.T) {
	for _, deg := range []int{90, 180, 270} {
		out, err := convert.RotatePDF(t.Context(), makePDF(t, 2), deg)
		require.NoError(t, err)
		require.Equal(t, 2, pagesOf(t, out.Data))

		ctx, err := api.ReadContext(t.Context(), bytes.NewReader(out.Data), model.NewDefaultConfiguration())
		require.NoError(t, err)
		require.NoError(t, api.ValidateContext(t.Context(), ctx))
		for page := 1; page <= 2; page++ {
			_, _, inh, err := ctx.PageDict(t.Context(), page, false)
			require.NoError(t, err)
			require.Equal(t, deg, inh.Rotate, "page %d", page)
		}
	}
}

func TestRotatePDF_badDegrees(t *testing.T) {
	_, err := convert.RotatePDF(t.Context(), makePDF(t, 1), 45)
	require.ErrorIs(t, err, convert.ErrBadRotation)
}

func TestPDF_garbageIsInvalid(t *testing.T) {
	garbage := []byte("this is definitely not a pdf")

	_, err := convert.PageCount(t.Context(), garbage)
	require.ErrorIs(t, err, convert.ErrPDFInvalid)
	_, err = convert.RotatePDF(t.Context(), garbage, 90)
	require.ErrorIs(t, err, convert.ErrPDFInvalid)
	_, err = convert.SelectPages(t.Context(), garbage, "1", true)
	require.ErrorIs(t, err, convert.ErrPDFInvalid)
	_, err = convert.MergePDF(t.Context(), [][]byte{garbage, garbage})
	require.ErrorIs(t, err, convert.ErrPDFInvalid)
	_, err = convert.PageCount(t.Context(), nil)
	require.ErrorIs(t, err, convert.ErrPDFInvalid)
}

func TestPDF_tooManyPages(t *testing.T) {
	_, err := convert.PageCount(t.Context(), makePDF(t, 501))
	require.ErrorIs(t, err, convert.ErrPDFTooManyPages)

	n, err := convert.PageCount(t.Context(), makePDF(t, 500))
	require.NoError(t, err)
	require.Equal(t, 500, n)
}

func TestPDF_tooLarge(t *testing.T) {
	_, err := convert.PageCount(t.Context(), make([]byte, convert.MaxInputBytes+1))
	require.ErrorIs(t, err, convert.ErrPDFTooLarge)
}

func TestPDF_cancelledContextTimesOut(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	_, err := convert.RotatePDF(ctx, makePDF(t, 1), 90)
	require.ErrorIs(t, err, convert.ErrTimeout)

	ctx, cancel = context.WithTimeout(t.Context(), time.Nanosecond)
	defer cancel()
	time.Sleep(time.Millisecond)
	_, err = convert.PageCount(ctx, makePDF(t, 1))
	require.ErrorIs(t, err, convert.ErrTimeout)
}

func TestParsePageRange(t *testing.T) {
	tests := []struct {
		name    string
		in      string
		n       int
		want    []int
		wantErr bool
	}{
		{"single", "3", 5, []int{3}, false},
		{"range", "2-4", 5, []int{2, 3, 4}, false},
		{"mixed with spaces", " 1 - 2 , 5 ", 5, []int{1, 2, 5}, false},
		{"unsorted and duplicates", "5,1,1-2", 5, []int{1, 2, 5}, false},
		{"single-page range", "2-2", 5, []int{2}, false},
		{"empty", "", 5, nil, true},
		{"blank", "   ", 5, nil, true},
		{"empty part", "1,,2", 5, nil, true},
		{"trailing comma", "1,", 5, nil, true},
		{"reversed", "4-2", 5, nil, true},
		{"zero", "0", 5, nil, true},
		{"over the end", "1-6", 5, nil, true},
		{"negative", "-3", 5, nil, true},
		{"open range", "2-", 5, nil, true},
		{"double dash", "1--3", 5, nil, true},
		{"letters", "a-b", 5, nil, true},
		{"words", "все", 5, nil, true},
		{"huge", "99999999999999999999", 5, nil, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := convert.ParsePageRange(tt.in, tt.n)
			if tt.wantErr {
				require.ErrorIs(t, err, convert.ErrBadPageRange)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tt.want, got)
		})
	}
}

// PDF operations must not create pdfcpu's config directory under HOME.
func TestPDF_doesNotTouchHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "xdg"))

	_, err := convert.MergePDF(t.Context(), [][]byte{makePDF(t, 1), makePDF(t, 1)})
	require.NoError(t, err)
	_, err = convert.RotatePDF(t.Context(), makePDF(t, 1), 90)
	require.NoError(t, err)

	entries, err := os.ReadDir(home)
	require.NoError(t, err)
	require.Empty(t, entries)
}

func TestParsePageRange_garbage(t *testing.T) {
	bad := []string{"", " ", "0", "3-1", "1-", "-1", "-", ",", "1,,2", "1,", ",1", "1-2-3",
		"a", "1;2", "١", "+1", "0-3", "99999999999999999999", "9999999", "1-9999999",
		"1 2", "2-1,3", "1.5"}
	for _, in := range bad {
		t.Run(in, func(t *testing.T) {
			_, err := convert.ParsePageRange(in, 10)
			require.ErrorIs(t, err, convert.ErrBadPageRange)
		})
	}

	_, err := convert.ParsePageRange("1", 0)
	require.ErrorIs(t, err, convert.ErrBadPageRange, "no pages: nothing is valid")
	_, err = convert.ParsePageRange(string(rune(0))+"1", 5)
	require.ErrorIs(t, err, convert.ErrBadPageRange)
	_, err = convert.ParsePageRange("1-"+strconv.Itoa(math.MaxInt32), 10)
	require.ErrorIs(t, err, convert.ErrBadPageRange)
}

func TestParsePageRange_valid(t *testing.T) {
	tests := []struct {
		in   string
		want []int
	}{
		{"1-3,5", []int{1, 2, 3, 5}},
		{" 5 , 1 - 3 ", []int{1, 2, 3, 5}},
		{"3,3,2-3", []int{2, 3}},
		{"10", []int{10}},
		{"1-10", []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}},
	}
	for _, tt := range tests {
		got, err := convert.ParsePageRange(tt.in, 10)
		require.NoError(t, err, tt.in)
		require.Equal(t, tt.want, got, tt.in)
	}
}
