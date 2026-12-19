package convert_test

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"io"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/convert"
)

// Sentinels of the properties parts, one per part.
const (
	officeCoreSentinel   = "SENTINEL-CORE-6a1d"
	officeAppSentinel    = "SENTINEL-APP-0e5b"
	officeCustomSentinel = "SENTINEL-CUSTOM-93c4"
)

// zipEntry is one entry of a package as stored.
type zipEntry struct {
	name   string
	method uint16
	crc    uint32
	body   string
}

func zipEntries(t *testing.T, data []byte) []zipEntry {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	require.NoError(t, err)
	var out []zipEntry
	for _, f := range zr.File {
		rc, err := f.Open()
		require.NoError(t, err)
		body, err := io.ReadAll(rc)
		require.NoError(t, err)
		require.NoError(t, rc.Close())
		out = append(out, zipEntry{name: f.Name, method: f.Method, crc: f.CRC32, body: string(body)})
	}
	return out
}

func TestStrip_office(t *testing.T) {
	core := `<cp:coreProperties xmlns:cp="http://schemas.openxmlformats.org/package/2006/metadata/core-properties" xmlns:dc="http://purl.org/dc/elements/1.1/">` +
		`<dc:creator>` + officeCoreSentinel + `</dc:creator></cp:coreProperties>`
	app := `<Properties xmlns="http://schemas.openxmlformats.org/officeDocument/2006/extended-properties"><Company>` +
		officeAppSentinel + `</Company></Properties>`
	custom := `<Properties xmlns="http://schemas.openxmlformats.org/officeDocument/2006/custom-properties" xmlns:vt="http://schemas.openxmlformats.org/officeDocument/2006/docPropsVTypes">` +
		`<property fmtid="{D5CDD505-2E9C-101B-9397-08002B2CF9AE}" pid="2" name="Client"><vt:lpwstr>` + officeCustomSentinel + `</vt:lpwstr></property></Properties>`
	props := map[string]bool{"docProps/core.xml": true, "docProps/app.xml": true, "docProps/custom.xml": true}
	src := zipOf(t, [][2]string{
		{"[Content_Types].xml", `<Types/>`},
		{"docProps/core.xml", core},
		{"word/document.xml", `<w:document><w:body>Договор</w:body></w:document>`},
		{"docProps/app.xml", app},
		{"customXml/item1.xml", `<b:Sources xmlns:b="http://schemas.openxmlformats.org/officeDocument/2006/bibliography"/>`},
		{"docProps/custom.xml", custom},
		{"docProps/thumbnail.jpeg", "\xFF\xD8\xFF\xE0thumbnail\xFF\xD9"},
	})
	before, err := convert.Inspect(t.Context(), src)
	require.NoError(t, err)
	require.Equal(t, []convert.MetaBlock{convert.BlockOfficeProps}, before.Blocks)
	require.Equal(t, officeCoreSentinel, fieldValue(t, before, "Office:Creator"))
	require.Equal(t, officeAppSentinel, fieldValue(t, before, "Office:Company"))
	require.EqualValues(t, 1, fieldValue(t, before, "Office:CustomProperties"))

	out, err := convert.Strip(t.Context(), src)

	require.NoError(t, err)
	in, got := zipEntries(t, src), zipEntries(t, out)
	require.Len(t, got, len(in))
	for i := range in {
		require.Equal(t, in[i].name, got[i].name, "names and order are kept")
		if props[in[i].name] {
			for _, s := range []string{officeCoreSentinel, officeAppSentinel, officeCustomSentinel} {
				require.NotContains(t, got[i].body, s, in[i].name)
			}
			continue
		}
		require.Equal(t, in[i], got[i], "an unrelated part is copied as it is")
	}
	after, err := convert.Inspect(t.Context(), out)
	require.NoError(t, err)
	require.True(t, after.Clean(), "got blocks %v", after.Blocks)
	require.Equal(t, convert.FileDOCX, after.Type)
}

// Repeated directory records point at the same stored data. The compressed
// input stays small, but copying each record would expand the output.
func TestStripOfficeOverlappingEntriesExceedOutputLimit(t *testing.T) {
	var original bytes.Buffer
	zw := zip.NewWriter(&original)
	for _, name := range []string{"[Content_Types].xml", "word/document.xml"} {
		w, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store})
		require.NoError(t, err)
		size := 16
		if name == "word/document.xml" {
			size = 1 << 20
		}
		_, err = w.Write(make([]byte, size))
		require.NoError(t, err)
	}
	require.NoError(t, zw.Close())
	src := original.Bytes()
	const endSize = 22 // no zip comment
	end := bytes.Clone(src[len(src)-endSize:])
	dirOffset := int(binary.LittleEndian.Uint32(end[16:20]))
	dir := src[dirOffset : len(src)-endSize]
	const copies = 51
	binary.LittleEndian.PutUint16(end[8:10], 2*copies)
	binary.LittleEndian.PutUint16(end[10:12], 2*copies)
	binary.LittleEndian.PutUint32(end[12:16], uint32(copies*len(dir)))
	var malformed bytes.Buffer
	malformed.Write(src[:dirOffset])
	for range copies {
		malformed.Write(dir)
	}
	malformed.Write(end)
	require.Less(t, malformed.Len(), convert.MaxInputBytes)
	typ, ok := convert.DetectType(malformed.Bytes())
	require.True(t, ok)
	require.Equal(t, convert.FileDOCX, typ)
	out, err := convert.Strip(t.Context(), malformed.Bytes())
	require.ErrorIs(t, err, convert.ErrOutputTooLarge)
	require.Empty(t, out)
}
