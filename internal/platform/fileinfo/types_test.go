package fileinfo

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/convert"
)

func TestDeclaredType(t *testing.T) {
	t.Parallel()
	tests := []struct {
		mime, name string
		want       convert.FileType
	}{
		{"image/jpeg", "a.pdf", convert.FileJPEG},
		{"image/jpg", "", convert.FileJPEG},
		{"image/heif", "", convert.FileHEIC},
		{"application/pdf", "", convert.FilePDF},
		{"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", "", convert.FileXLSX},
		{"application/octet-stream", "IMG_1.HEIC", convert.FileHEIC},
		{"", "a.docx", convert.FileDOCX},
		{"", "a.PPTX", convert.FilePPTX},
		{"", "a.bin", ""},
		{"", "", ""},
		{"video/mp4", "a.jpg", ""},
	}
	for _, tt := range tests {
		require.Equal(t, tt.want, DeclaredType(tt.mime, tt.name), "%q %q", tt.mime, tt.name)
	}
}

func TestTypes_named(t *testing.T) {
	t.Parallel()
	exts := map[convert.FileType]string{
		convert.FileJPEG: "jpg", convert.FilePNG: "png", convert.FileWebP: "webp", convert.FileHEIC: "heic",
		convert.FilePDF: "pdf", convert.FileDOCX: "docx", convert.FileXLSX: "xlsx", convert.FilePPTX: "pptx",
	}
	for ft, ext := range exts {
		require.Equal(t, ext, Ext(ft))
		require.Equal(t, ft, DeclaredType("", "a."+ext), "the extension reads back")
		require.NotEmpty(t, typeName(ft))
	}
}
