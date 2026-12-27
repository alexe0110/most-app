package fileinfo

import (
	"path/filepath"
	"strings"

	"github.com/alexe0110/most-app/internal/platform/convert"
)

// DeclaredType is the type of a file by what its sender declared: the MIME type or,
// when it is missing or generic, the extension of the name. "" for a type the
// package has nothing to say about. It only decides what to offer: the real type is
// found from the bytes later.
func DeclaredType(mime, name string) convert.FileType {
	switch mime {
	case "image/jpeg", "image/jpg":
		return convert.FileJPEG
	case "image/png":
		return convert.FilePNG
	case "image/webp":
		return convert.FileWebP
	case "image/heic", "image/heif":
		return convert.FileHEIC
	case "application/pdf":
		return convert.FilePDF
	case "application/vnd.openxmlformats-officedocument.wordprocessingml.document":
		return convert.FileDOCX
	case "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet":
		return convert.FileXLSX
	case "application/vnd.openxmlformats-officedocument.presentationml.presentation":
		return convert.FilePPTX
	case "", "application/octet-stream":
		return typeByExt(name)
	}
	return ""
}

func typeByExt(name string) convert.FileType {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".jpg", ".jpeg":
		return convert.FileJPEG
	case ".png":
		return convert.FilePNG
	case ".webp":
		return convert.FileWebP
	case ".heic", ".heif":
		return convert.FileHEIC
	case ".pdf":
		return convert.FilePDF
	case ".docx":
		return convert.FileDOCX
	case ".xlsx":
		return convert.FileXLSX
	case ".pptx":
		return convert.FilePPTX
	}
	return ""
}

// Ext is the extension of a file of the given type, without the dot.
func Ext(t convert.FileType) string {
	if t == convert.FileJPEG {
		return "jpg"
	}
	return string(t)
}

// TypeName is the type as the texts write it, "" for an unknown one.
func TypeName(t convert.FileType) string {
	switch t {
	case convert.FileJPEG:
		return typeJPEG
	case convert.FilePNG:
		return typePNG
	case convert.FileWebP:
		return typeWebP
	case convert.FileHEIC:
		return typeHEIC
	case convert.FilePDF:
		return typePDF
	case convert.FileDOCX:
		return typeDOCX
	case convert.FileXLSX:
		return typeXLSX
	case convert.FilePPTX:
		return typePPTX
	}
	return ""
}
