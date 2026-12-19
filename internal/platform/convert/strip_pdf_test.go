package convert_test

import (
	"bytes"
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/convert"
)

// Sentinels of makeMetaPDF, one per place, so a leftover names the place that
// was not cleaned.
const (
	pdfInfoSentinel    = "SENTINEL-INFO-41f2"
	pdfDocXMPSentinel  = "SENTINEL-DOCXMP-8c07"
	pdfPageXMPSentinel = "SENTINEL-PAGEXMP-d93b"
)

// makeMetaPDF is a two-page PDF with metadata in every place Strip cleans: a
// standard and a custom Info entry, the catalog's XMP stream and an XMP stream
// of the second page. Nothing is compressed, so the sentinels are in the raw
// bytes.
func makeMetaPDF(t *testing.T) []byte {
	t.Helper()
	conf := model.NewDefaultConfiguration()
	conf.WriteObjectStream, conf.WriteXRefStream = false, false
	pctx, err := api.ReadAndValidate(t.Context(), bytes.NewReader(makePDF(t, 2)), conf)
	require.NoError(t, err)
	info, err := pctx.DereferenceDict(*pctx.Info)
	require.NoError(t, err)
	info["Author"] = types.StringLiteral(pdfInfoSentinel)
	info["Department"] = types.StringLiteral(pdfInfoSentinel + "-custom")
	pctx.RootDict["Metadata"] = xmpStream(t, pctx, pdfDocXMPSentinel)
	page, _, _, err := pctx.PageDict(t.Context(), 2, false)
	require.NoError(t, err)
	page["Metadata"] = xmpStream(t, pctx, pdfPageXMPSentinel)

	var out bytes.Buffer
	require.NoError(t, api.WriteContext(t.Context(), pctx, &out))
	return out.Bytes()
}

// xmpStream adds an uncompressed XMP stream whose title is value.
func xmpStream(t *testing.T, pctx *model.Context, value string) types.IndirectRef {
	t.Helper()
	packet := `<x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#">` +
		`<rdf:Description xmlns:dc="http://purl.org/dc/elements/1.1/" rdf:about=""><dc:title>` + value +
		`</dc:title></rdf:Description></rdf:RDF></x:xmpmeta>`
	sd := types.StreamDict{
		Dict:    types.Dict{"Type": types.Name("Metadata"), "Subtype": types.Name("XML")},
		Content: []byte(packet),
	}
	require.NoError(t, sd.Encode())
	ref, err := pctx.IndRefForNewObject(sd)
	require.NoError(t, err)
	return *ref
}

// pdfObjectsText is every object of a PDF as text, streams decoded: what a
// reader can find in it, object streams and compression aside.
func pdfObjectsText(t *testing.T, pctx *model.Context) string {
	t.Helper()
	var sb bytes.Buffer
	for _, e := range pctx.Table {
		if e == nil || e.Free || e.Object == nil {
			continue
		}
		sb.WriteString(e.Object.PDFString())
		if sd, ok := e.Object.(types.StreamDict); ok {
			require.NoError(t, sd.DecodeWithLimit(convert.MaxInputBytes))
			sb.Write(sd.Content)
		}
	}
	return sb.String()
}

func TestStrip_pdf(t *testing.T) {
	src := makeMetaPDF(t)
	sentinels := []string{pdfInfoSentinel, pdfDocXMPSentinel, pdfPageXMPSentinel}
	for _, s := range sentinels {
		require.Contains(t, string(src), s, "the fixture carries it")
	}
	before, err := convert.Inspect(t.Context(), src)
	require.NoError(t, err)
	require.ElementsMatch(t, []convert.MetaBlock{convert.BlockPDFInfo, convert.BlockXMP, convert.BlockPageXMP}, before.Blocks)
	require.EqualValues(t, 1, fieldValue(t, before, "PDF:PageMetadata"))
	require.Equal(t, pdfInfoSentinel, fieldValue(t, before, "PDF:Author"))

	out, err := convert.Strip(t.Context(), src)

	require.NoError(t, err)
	for _, s := range sentinels {
		require.NotContains(t, string(out), s)
	}
	pctx, err := api.ReadAndValidate(t.Context(), bytes.NewReader(out), model.NewDefaultConfiguration())
	require.NoError(t, err)
	require.Equal(t, 2, pctx.PageCount, "no page is lost")
	require.NotNil(t, pctx.Info)
	info, err := pctx.DereferenceDict(*pctx.Info)
	require.NoError(t, err)
	require.Empty(t, info, "the info dictionary is empty")
	require.NotContains(t, pctx.RootDict, "Metadata")
	for i := 1; i <= pctx.PageCount; i++ {
		page, _, _, err := pctx.PageDict(t.Context(), i, false)
		require.NoError(t, err)
		require.NotContains(t, page, "Metadata", "page %d", i)
	}
	objects := pdfObjectsText(t, pctx)
	for _, s := range sentinels {
		require.NotContains(t, objects, s, "in no object, compressed or not")
	}

	after, err := convert.Inspect(t.Context(), out)
	require.NoError(t, err)
	require.True(t, after.Clean(), "got blocks %v", after.Blocks)
	_, found := after.Field("PDF:PageMetadata")
	require.False(t, found)
	require.EqualValues(t, 2, fieldValue(t, after, "PDF:Pages"))
}

func TestStrip_pdfDoesNotRestampItself(t *testing.T) {
	out, err := convert.Strip(t.Context(), fixture(t, "word.pdf"))

	require.NoError(t, err)
	for _, key := range []string{"/Producer", "/Creator", "/Author", "/ModDate", "/CreationDate", "/Metadata", "pdfcpu"} {
		require.NotContains(t, string(out), key)
	}
	after, err := convert.Inspect(t.Context(), out)
	require.NoError(t, err)
	require.EqualValues(t, 1, fieldValue(t, after, "PDF:Pages"))
	require.Equal(t, convert.ContentText, fieldValue(t, after, "PDF:Content"), "the page content is untouched")
}

// rawPDF assembles a PDF from object bodies (object n+1 is bodies[n]) with a
// correct xref, so hostile page trees reach the page walkers and not the repair
// code for a damaged table.
func rawPDF(bodies []string) []byte {
	var b bytes.Buffer
	b.WriteString("%PDF-1.4\n")
	offsets := make([]int, len(bodies))
	for i, body := range bodies {
		offsets[i] = b.Len()
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, body)
	}
	xref := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(bodies)+1)
	for _, off := range offsets {
		fmt.Fprintf(&b, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&b, "trailer\n<</Size %d /Root 1 0 R>>\nstartxref\n%d\n%%%%EOF\n", len(bodies)+1, xref)
	return b.Bytes()
}

// hostileTree is a page tree where a page with /Metadata hides from a walker
// that trusts /Count or follows Kids naively. pageXMP > 0 is how many pages
// with /Metadata Inspect must find, and Strip must leave none; 0 means the
// file may also be refused.
type hostileTree struct {
	bodies  []string
	pageXMP int64
}

func hostilePageTrees() map[string]hostileTree {
	const xmp = `<</Type/Metadata/Subtype/XML/Length 3>>stream` + "\nabc\nendstream"
	page := func(extra string) string { return `<</Type/Page/Parent 2 0 R/MediaBox[0 0 10 10]` + extra + `>>` }
	catalog := `<</Type/Catalog/Pages 2 0 R>>`
	return map[string]hostileTree{
		"wrong inner count": {[]string{catalog,
			`<</Type/Pages/Kids[3 0 R]/Count 1>>`,
			`<</Type/Pages/Parent 2 0 R/Kids[4 0 R 5 0 R]/Count 0>>`,
			page(""), page(`/Metadata 6 0 R`), xmp}, 1},
		// A /Page is a leaf whatever else it holds, as for pdfcpu's validation.
		"page with /Kids": {[]string{catalog,
			`<</Type/Pages/Kids[3 0 R]/Count 1>>`,
			page(`/Kids[4 0 R]/Metadata 5 0 R`), page(""), xmp}, 1},
		"page with /Kids null": {[]string{catalog,
			`<</Type/Pages/Kids[3 0 R]/Count 1>>`,
			page(`/Kids null/Metadata 4 0 R`), xmp}, 1},
		"page shared by two nodes": {[]string{catalog,
			`<</Type/Pages/Kids[3 0 R 3 0 R 5 0 R]/Count 3>>`,
			page(`/Metadata 6 0 R`), page(""), page(`/Metadata 7 0 R`), xmp, xmp}, 0},
		"cycle back to the root": {[]string{catalog,
			`<</Type/Pages/Kids[3 0 R 5 0 R]/Count 2>>`,
			`<</Type/Pages/Parent 2 0 R/Kids[2 0 R 4 0 R]/Count 1>>`,
			page(""), page(`/Metadata 6 0 R`), xmp}, 0},
		"kid is not a dictionary": {[]string{catalog,
			`<</Type/Pages/Kids[3 0 R 5 0 R]/Count 2>>`,
			`42`, page(""), page(`/Metadata 6 0 R`), xmp}, 0},
	}
}

// Every hostile tree ends in one of two ways: the file is refused, or Strip and
// Inspect agree on the pages, so no page with /Metadata passes the check.
func TestStrip_pdfHostilePageTreeNeverPassesDirty(t *testing.T) {
	for name, tree := range hostilePageTrees() {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			src := rawPDF(tree.bodies)

			before, err := convert.Inspect(ctx, src)
			if tree.pageXMP > 0 {
				require.NoError(t, err)
				require.Equal(t, tree.pageXMP, fieldValue(t, before, "PDF:PageMetadata"))
			}
			if err != nil {
				_, err = convert.Strip(ctx, src)
				require.Error(t, err, "a tree Inspect refuses is not rewritten either")
				return
			}
			out, err := convert.Strip(ctx, src)
			if tree.pageXMP > 0 {
				require.NoError(t, err)
			}
			if err != nil {
				return
			}
			after, err := convert.Inspect(ctx, out)
			if tree.pageXMP > 0 {
				require.NoError(t, err)
				pctx, err := api.ReadAndValidate(ctx, bytes.NewReader(out), model.NewDefaultConfiguration())
				require.NoError(t, err)
				require.NotContains(t, pdfObjectsText(t, pctx), "/Metadata", "the page's XMP is gone from every object")
			}
			if err != nil {
				return
			}
			if _, dirty := before.Field("PDF:PageMetadata"); dirty {
				_, still := after.Field("PDF:PageMetadata")
				require.False(t, still, "a page with /Metadata survived Strip: %v", after.Blocks)
			}
		})
	}
}

func TestStrip_pdfDeepPageTreeIsBounded(t *testing.T) {
	const depth = 3000
	bodies := []string{`<</Type/Catalog/Pages 2 0 R>>`}
	for i := 0; i < depth; i++ {
		bodies = append(bodies, fmt.Sprintf(`<</Type/Pages/Parent %d 0 R/Kids[%d 0 R]/Count 1>>`, max(i+1, 2), i+3))
	}
	bodies = append(bodies, `<</Type/Page/MediaBox[0 0 10 10]>>`)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	src := rawPDF(bodies)

	done := make(chan struct{})
	go func() {
		defer close(done)
		// Only termination is checked: refusing the tree and reading it are
		// both fine, so the results are not.
		_, _ = convert.Inspect(ctx, src)
		_, _ = convert.Strip(ctx, src)
	}()
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("deep page tree did not finish")
	}
}

func TestStrip_pdfCancelledContextStops(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	_, err := convert.Strip(ctx, makeMetaPDF(t))

	require.Error(t, err)
}
