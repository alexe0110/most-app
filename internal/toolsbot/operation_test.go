package toolsbot_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/toolsbot"
)

func TestParseOperations(t *testing.T) {
	tests := []struct {
		name, raw string
		want      toolsbot.Operations
		wantErr   string
	}{
		{name: "empty"},
		{name: "blank", raw: " \n"},
		{name: "one", raw: "compress", want: toolsbot.Operations{toolsbot.OpCompress}},
		{name: "all, in the order of the menu", raw: "file_clean,file_info,pdf_merge,pdf_pages,pdf_rotate,webp_jpg, compress ,photo_pdf",
			want: toolsbot.Operations{toolsbot.OpPhotoPDF, toolsbot.OpCompress, toolsbot.OpWebPJPG, toolsbot.OpPDFRotate,
				toolsbot.OpPDFPages, toolsbot.OpPDFMerge, toolsbot.OpFileInfo, toolsbot.OpFileClean}},
		{name: "unknown", raw: "compress,rotate", wantErr: `unknown operation "rotate"`},
		{name: "another case", raw: "Compress", wantErr: `unknown operation "Compress"`},
		{name: "an empty name", raw: "compress,", wantErr: `unknown operation ""`},
		{name: "twice", raw: "compress, compress", wantErr: `operation "compress" is listed twice`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := toolsbot.ParseOperations(tt.raw)
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tt.want, got)
		})
	}
}
