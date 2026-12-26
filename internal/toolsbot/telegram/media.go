package telegram

import (
	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/platform/fileop"
	"github.com/alexe0110/most-app/internal/platform/tg"
)

// image is a picture the bot may work on, as Telegram described it: the bytes
// are downloaded only when an operation runs.
type image struct {
	msgID  int // orders the pages: updates come out of order
	fileID string
	size   int64  // declared; 0 when unknown
	name   string // of the user's file, made safe by baseName; "" for a photo
	webp   bool
}

// received is what one message or one album brought.
type received struct {
	images []image
	files  bool // there is a photo or a file at all
	// What is not taken, by the reason.
	large, undecodable, foreign int
}

// take sorts out one message. The declared size is checked here, before any
// download; an unknown one is left to the download.
func (r *received) take(m *models.Message) {
	r.files = r.files || isFile(m)
	img := image{msgID: m.ID}
	switch sizes, doc := stillOf(m), m.Document; {
	case !isFile(m):
		r.foreign++
		return
	case len(sizes) > 0:
		largest := sizes[len(sizes)-1]
		img.fileID, img.size = largest.FileID, int64(largest.FileSize)
	case doc != nil && fileop.KnownUndecodableImage(doc.MimeType, doc.FileName):
		r.undecodable++
		return
	case doc != nil && fileop.SupportedImageMIME(doc.MimeType):
		img.fileID, img.size, img.name = doc.FileID, doc.FileSize, baseName(doc.FileName)
		img.webp = doc.MimeType == "image/webp"
	default:
		r.foreign++
		return
	}
	if img.size > tg.MaxFileBytes {
		r.large++
		return
	}
	r.images = append(r.images, img)
}

// stillOf is the photo of a message in all its sizes, the largest last. A live
// photo has a still one too.
func stillOf(m *models.Message) []models.PhotoSize {
	if len(m.Photo) == 0 && m.LivePhoto != nil {
		return m.LivePhoto.Photo
	}
	return m.Photo
}
