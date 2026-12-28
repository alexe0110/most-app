package fileop

import (
	"bytes"
	"context"
	"io"
	"math"
	"regexp"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/go-pdf/fpdf"
	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/convert"
)

// testPDF has one page per width (in mm), so a page is known by its width.
func testPDF(t testing.TB, widths ...int) []byte {
	t.Helper()
	p := fpdf.New("P", "mm", "A4", "")
	for _, w := range widths {
		p.AddPageFormat("P", fpdf.SizeType{Wd: float64(w), Ht: 300})
	}
	var out bytes.Buffer
	require.NoError(t, p.Output(&out))
	return out.Bytes()
}

// readPDF opens a PDF with the reader the engine uses.
func readPDF(t testing.TB, pdf []byte) *model.Context {
	t.Helper()
	doc, err := api.ReadAndValidate(t.Context(), bytes.NewReader(pdf), model.NewStatelessConfiguration())
	require.NoError(t, err)
	return doc
}

// pagesOf lists the width in mm and the rotation in degrees of every page.
func pagesOf(t testing.TB, pdf []byte) (widths, rotations []int) {
	t.Helper()
	doc := readPDF(t, pdf)
	for page := 1; page <= doc.PageCount; page++ {
		_, _, attrs, err := doc.PageDict(t.Context(), page, false)
		require.NoError(t, err)
		widths = append(widths, int(math.Round(attrs.MediaBox.Width()*25.4/72)))
		rotations = append(rotations, attrs.Rotate)
	}
	return widths, rotations
}

// drawnPicture matches a picture placed on a page: its width and height.
var drawnPicture = regexp.MustCompile(`q (\S+) 0 0 (\S+) \S+ \S+ cm /I\S+ Do Q`)

// pictureAspects lists the width-to-height ratio of the one picture drawn on
// each page.
func pictureAspects(t testing.TB, pdf []byte) []float64 {
	t.Helper()
	doc := readPDF(t, pdf)
	aspects := make([]float64, doc.PageCount)
	for i := range aspects {
		r, err := pdfcpu.ExtractPageContent(t.Context(), doc, i+1)
		require.NoError(t, err)
		content, err := io.ReadAll(r)
		require.NoError(t, err)
		drawn := drawnPicture.FindAllSubmatch(content, -1)
		require.Len(t, drawn, 1, "page %d", i+1)
		w, err := strconv.ParseFloat(string(drawn[0][1]), 64)
		require.NoError(t, err)
		h, err := strconv.ParseFloat(string(drawn[0][2]), 64)
		require.NoError(t, err)
		aspects[i] = w / h
	}
	return aspects
}

func TestEditPages(t *testing.T) {
	t.Parallel()
	src := testPDF(t, 101, 102, 103, 104, 105)
	all := []int{101, 102, 103, 104, 105}
	tests := []struct {
		name   string
		run    func(ctx context.Context) (Result, error)
		widths []int
		turned int
	}{
		{"keep a range", func(ctx context.Context) (Result, error) { return SelectPages(ctx, src, "2-3", true) }, []int{102, 103}, 0},
		{"keep in page order, not as typed", func(ctx context.Context) (Result, error) { return SelectPages(ctx, src, "5, 1,3", true) }, []int{101, 103, 105}, 0},
		{"drop a range", func(ctx context.Context) (Result, error) { return SelectPages(ctx, src, "2-3", false) }, []int{101, 104, 105}, 0},
		{"drop one", func(ctx context.Context) (Result, error) { return SelectPages(ctx, src, "5", false) }, []int{101, 102, 103, 104}, 0},
		{"merge in the order given", func(ctx context.Context) (Result, error) {
			return Merge(ctx, [][]byte{testPDF(t, 120, 121), testPDF(t, 110), src})
		}, []int{120, 121, 110, 101, 102, 103, 104, 105}, 0},
		{"turn right", func(ctx context.Context) (Result, error) { return Rotate(ctx, src, 90) }, all, 90},
		{"turn upside down", func(ctx context.Context) (Result, error) { return Rotate(ctx, src, 180) }, all, 180},
		{"turn left", func(ctx context.Context) (Result, error) { return Rotate(ctx, src, 270) }, all, 270},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			res, err := tt.run(t.Context())

			require.NoError(t, err)
			widths, rotations := pagesOf(t, res.Data)
			require.Equal(t, tt.widths, widths)
			require.Equal(t, slices.Repeat([]int{tt.turned}, len(tt.widths)), rotations)
			require.Equal(t, len(tt.widths), res.Pages)
			require.Zero(t, res.Width)
			require.Zero(t, res.Height)
		})
	}
}

func TestPDF_errors(t *testing.T) {
	t.Parallel()
	src, garbage := testPDF(t, 101, 102), []byte("plain text")
	big := make([]byte, convert.MaxInputBytes/2+1)
	long := testPDF(t, slices.Repeat([]int{100}, convert.MaxPDFPages+1)...)
	tests := []struct {
		name string
		run  func(ctx context.Context) (Result, error)
		want error
	}{
		{"page past the end", func(ctx context.Context) (Result, error) { return SelectPages(ctx, src, "3", true) }, convert.ErrBadPageRange},
		{"not a range", func(ctx context.Context) (Result, error) { return SelectPages(ctx, src, "abc", true) }, convert.ErrBadPageRange},
		{"no pages left", func(ctx context.Context) (Result, error) { return SelectPages(ctx, src, "1-2", false) }, convert.ErrBadPageRange},
		{"rotation by a part of a turn", func(ctx context.Context) (Result, error) { return Rotate(ctx, src, 45) }, convert.ErrBadRotation},
		{"rotate garbage", func(ctx context.Context) (Result, error) { return Rotate(ctx, garbage, 90) }, convert.ErrPDFInvalid},
		{"merge garbage", func(ctx context.Context) (Result, error) { return Merge(ctx, [][]byte{src, garbage}) }, convert.ErrPDFInvalid},
		{"merge too much", func(ctx context.Context) (Result, error) { return Merge(ctx, [][]byte{big, big}) }, convert.ErrPDFTooLarge},
		{"merge past the page limit", func(ctx context.Context) (Result, error) { return Merge(ctx, [][]byte{src, long}) }, convert.ErrPDFTooManyPages},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			res, err := tt.run(t.Context())

			require.ErrorIs(t, err, tt.want)
			require.Empty(t, res)
		})
	}
}

func TestPageCount(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		pdf   []byte
		pages int
		want  error
	}{
		{"counted", testPDF(t, 101, 102, 103), 3, nil},
		{"garbage", []byte("plain text"), 0, convert.ErrPDFInvalid},
		{"too large", make([]byte, convert.MaxInputBytes+1), 0, convert.ErrPDFTooLarge},
		{"too many pages", testPDF(t, slices.Repeat([]int{100}, convert.MaxPDFPages+1)...), 0, convert.ErrPDFTooManyPages},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			pages, err := PageCount(t.Context(), tt.pdf)

			require.ErrorIs(t, err, tt.want)
			require.Equal(t, tt.pages, pages)
		})
	}
}

func TestEditPDF_deadline(t *testing.T) {
	t.Parallel()
	const limit = 20 * time.Second
	start := time.Now()

	_, err := editPDF(t.Context(), func(ctx context.Context) (convert.EditedPDF, error) {
		deadline, ok := ctx.Deadline()
		require.True(t, ok)
		require.False(t, deadline.Before(start.Add(limit)))
		require.False(t, deadline.After(time.Now().Add(limit)))
		return convert.EditedPDF{Data: testPDF(t, 100)}, nil
	})

	require.NoError(t, err)
}

// A result over the input limit can't be counted, but it is still a result.
func TestEditPDF_failedCountLeavesPagesUnknown(t *testing.T) {
	t.Parallel()
	made := make([]byte, convert.MaxInputBytes+1)

	res, err := editPDF(t.Context(), func(context.Context) (convert.EditedPDF, error) {
		return convert.EditedPDF{Data: made, SignatureLost: true}, nil
	})

	require.NoError(t, err)
	require.Len(t, res.Data, len(made))
	require.Zero(t, res.Pages)
	require.True(t, res.SignatureLost)
}
