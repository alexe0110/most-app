package telegram

import (
	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/platform/convert"
	"github.com/alexe0110/most-app/internal/platform/fileinfo"
	"github.com/alexe0110/most-app/internal/platform/fileop"
	"github.com/alexe0110/most-app/internal/platform/tg"
	"github.com/alexe0110/most-app/internal/toolsbot"
)

// kind is what files of one draft have in common: what can be done with them. The
// order is the one in which a mixed album is taken.
type kind int

const (
	kindImage kind = iota
	kindPDF
	kindOther // only its metadata is of use: HEIC, Office
	kinds     // how many there are
)

// source is a file the bot may work on, as Telegram described it: the bytes are
// downloaded only when an operation runs, and only they tell the real type.
type source struct {
	msgID  int    // orders the pages: updates come out of order
	album  string // that the message is a part of; "" when none
	fileID string
	size   int64 // declared; 0 when unknown
	// width and height in pixels are declared for a photo only.
	width, height int
	name          string // of the user's file, made safe by baseName; "" for a photo
	kind          kind
	typ           convert.FileType // declared; "" for a photo: Telegram has made it anew, without metadata
	pages         int              // of a PDF, once they are counted
}

// received is what one message or one album brought.
type received struct {
	files [kinds][]source
	any   bool // there is a photo or a file at all
	// What is not taken, by the reason.
	large, undecodable, foreign int
}

// count is how many files there are, taken or not.
func (r received) count() int {
	n := r.large + r.undecodable + r.foreign
	for _, files := range r.files {
		n += len(files)
	}
	return n
}

// take sorts out one message by what ops can do. The declared size is checked here,
// before any download; an unknown one is left to the download.
func (r *received) take(m *models.Message, ops toolsbot.Operations) {
	r.any = r.any || isFile(m)
	if !isFile(m) {
		r.foreign++
		return
	}
	src, ok := sourceOf(m)
	switch {
	case ok && takes(ops, src.kind):
	case undecodable(m.Document) && convertsImages(ops) && !readsMetadata(ops):
		r.undecodable++
		return
	default:
		r.foreign++
		return
	}
	if src.size > tg.MaxFileBytes {
		r.large++
		return
	}
	r.files[src.kind] = append(r.files[src.kind], src)
}

// undecodable reports an image that no operation on images can read.
func undecodable(doc *models.Document) bool {
	return doc != nil && fileop.KnownUndecodableImage(doc.MimeType, doc.FileName)
}

// sourceOf describes the photo or the file of a message; ok is false for a type the
// bot has nothing for.
func sourceOf(m *models.Message) (src source, ok bool) {
	src.msgID, src.album = m.ID, m.MediaGroupID
	if sizes := stillOf(m); len(sizes) > 0 {
		largest := sizes[len(sizes)-1]
		src.fileID, src.size = largest.FileID, int64(largest.FileSize)
		src.width, src.height = largest.Width, largest.Height
		return src, true
	}
	doc := m.Document
	if doc == nil {
		return source{}, false
	}
	src.fileID, src.size, src.name = doc.FileID, doc.FileSize, baseName(doc.FileName)
	src.typ = fileinfo.DeclaredType(doc.MimeType, doc.FileName)
	switch {
	case src.typ == "":
		return source{}, false
	case src.typ == convert.FilePDF:
		src.kind = kindPDF
	case !fileop.SupportedImageMIME(doc.MimeType) || undecodable(doc):
		src.kind = kindOther
	}
	return src, true
}

// facts is what Telegram declared of the file: «JPG · 1600×1200 · 840 КБ». The file is
// never downloaded for it.
func (s source) facts() string {
	name, pixels, count, size := fileinfo.TypeName(s.typ), "", "", ""
	if s.kind == kindImage && s.typ == "" {
		name = nameTypeJPG // of any photo: Telegram makes it one
	}
	if s.width > 0 && s.height > 0 {
		pixels = dimensions(s.width, s.height)
	}
	if s.pages > 0 {
		count = shortPages(s.pages)
	}
	if s.size > 0 {
		size = humanSize(int(s.size))
	}
	return facts(name, pixels, count, size)
}

// stillOf is the photo of a message in all its sizes, the largest last. A live
// photo has a still one too.
func stillOf(m *models.Message) []models.PhotoSize {
	if len(m.Photo) == 0 && m.LivePhoto != nil {
		return m.LivePhoto.Photo
	}
	return m.Photo
}
