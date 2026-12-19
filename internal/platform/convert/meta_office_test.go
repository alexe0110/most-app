package convert_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/convert"
)

// A property the screen has no label for is metadata all the same: the file is
// not called clean, and Strip removes it.
func TestInspect_officePropertyWithoutLabelIsMetadata(t *testing.T) {
	const (
		coreNS = `xmlns:cp="http://schemas.openxmlformats.org/package/2006/metadata/core-properties" xmlns:dc="http://purl.org/dc/elements/1.1/"`
		appNS  = `xmlns="http://schemas.openxmlformats.org/officeDocument/2006/extended-properties"`
	)
	tests := []struct {
		name, part, body string
		dirty            bool
	}{
		{"language", "docProps/core.xml", `<cp:coreProperties ` + coreNS + `><dc:language>ru-RU</dc:language></cp:coreProperties>`, true},
		{"content status", "docProps/core.xml", `<cp:coreProperties ` + coreNS + `><cp:contentStatus>Черновик</cp:contentStatus></cp:coreProperties>`, true},
		{"editing time", "docProps/app.xml", `<Properties ` + appNS + `><TotalTime>42</TotalTime></Properties>`, true},
		{"link base", "docProps/app.xml", `<Properties ` + appNS + `><HyperlinkBase>\\fs\ann</HyperlinkBase></Properties>`, true},
		{"empty part", "docProps/core.xml", `<cp:coreProperties ` + coreNS + `/>`, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			src := zipOf(t, [][2]string{{"[Content_Types].xml", "<Types/>"}, {"word/document.xml", "<w/>"}, {tt.part, tt.body}})

			info, err := convert.Inspect(t.Context(), src)

			require.NoError(t, err)
			require.Equal(t, tt.dirty, !info.Clean(), "blocks %v", info.Blocks)
			require.Zero(t, info.FieldCount(), "nothing on the screen to show for it")
			out, err := convert.Strip(t.Context(), src)
			require.NoError(t, err)
			after, err := convert.Inspect(t.Context(), out)
			require.NoError(t, err)
			require.True(t, after.Clean(), "the emptied part has no property left")
		})
	}
}
