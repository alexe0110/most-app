package telegram

import (
	"cmp"
	"context"
	"mime"
	"slices"
	"strings"
	"time"

	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/platform/tg"
	"github.com/alexe0110/most-app/internal/stickerbot"
)

// Bounds of one album. Telegram puts at most 10 messages in one, so the counts
// only guard the memory; the bytes are what the user's files declare.
const (
	albumLifetime  = 10 * time.Second // from its first part to the question or the start
	maxAlbumImages = 10
	maxAlbumBytes  = 100 << 20
	maxAlbumParts  = 100 // message ids kept of one album
)

// albumKey names a media group; its id alone is not promised to be unique.
type albumKey struct {
	user, chat int64
	group      string
}

type partKind int

const (
	partImage  partKind = iota // a photo or a file that may be an image
	partMoving                 // a video or an animation
	partOther                  // a file of another kind
	partHeavy                  // an image over the Bot API's download limit
)

// albumPart is one message of an album: ids and sizes, never the file or the
// caption, of which only emoji are kept.
type albumPart struct {
	msg      int
	kind     partKind
	fileID   string
	size     int64
	labelled bool     // Telegram or the file's type says it is an image
	emoji    []string // the caption, if it is emoji only
}

func partOf(m *models.Message) albumPart {
	p := albumPart{msg: m.ID, kind: partOther}
	p.emoji, _ = stickerbot.ParseEmoji(m.Caption) // nil: another caption, or none
	d := m.Document
	switch n := len(m.Photo); {
	case m.Animation != nil || m.Video != nil: // before Document: an animation carries one too
		p.kind = partMoving
	case n > 0:
		size := m.Photo[n-1] // the largest one comes last
		p.kind, p.fileID, p.size, p.labelled = partImage, size.FileID, int64(size.FileSize), true
	case d == nil:
	case d.FileSize > tg.MaxFileBytes && mayBeImage(d.MimeType):
		p.kind = partHeavy
	case mayBeImage(d.MimeType):
		p.kind, p.fileID, p.size, p.labelled = partImage, d.FileID, d.FileSize, imageMIMEHint(d.MimeType)
	case strings.HasPrefix(d.MimeType, "video/"):
		p.kind = partMoving
	}
	return p
}

// mayBeImage reports a file whose type does not clearly name something else: an
// album has no place to ask about one file, so its bytes decide when it is added.
func mayBeImage(label string) bool {
	typ, _, err := mime.ParseMediaType(label)
	return err != nil || typ == "application/octet-stream" || strings.HasPrefix(typ, "image/")
}

// collected is an album while its parts arrive.
type collected struct {
	since time.Time // the first part
	parts []albumPart
}

// add keeps a part unless the album has it: Telegram may deliver it twice.
func (c *collected) add(p albumPart, now time.Time) {
	if len(c.parts) == 0 {
		c.since = now
	}
	if len(c.parts) < maxAlbumParts && !slices.ContainsFunc(c.parts, func(q albumPart) bool { return q.msg == p.msg }) {
		c.parts = append(c.parts, p)
	}
}

// albumStage is what an album waits for.
type albumStage int

const (
	albumEmpty   albumStage = iota // an image: none has come yet
	albumSingle                    // nothing: its one image went the way of a lone picture
	albumWaiting                   // an emoji
	albumRunning                   // its batch
	albumFailed                    // «Повторить» for the images that were not added
	albumDone                      // nothing: added or canceled
)

// album is a media group after its parts stopped coming. It outlives its batch,
// so that a late part or a repeated update is recognized.
type album struct {
	key    albumKey
	stage  albumStage
	tok    string      // of its buttons; every screen gets a new one
	images []albumPart // still to add, by message id: the order in the chat
	bytes  int64       // declared by images
	skips  albumSkips
	noted  bool                   // the user has read about skips
	seen   []int                  // message ids of all the parts met
	emoji  []string               // the choice
	intro  string                 // shown above the question: the result of the batch before it
	packs  []stickerbot.BatchPack // of the batch before it, for their links
	rest   bool                   // images are what that batch left
	single string                 // the token of its one image, once it went that way
	msg    int                    // the message with the question or the result; 0 sends a new one
	below  bool                   // the status goes below msg: the user has written since, or msg has a result to keep
	late   bool                   // the user was told that a part came too late
	stop   context.CancelFunc
}

// albumSkips counts the parts that were not taken, by reason.
type albumSkips struct{ foreign, moving, heavy, extra int }

// fresh leaves the parts not met before, by message id.
func (a *album) fresh(parts []albumPart) []albumPart {
	out := slices.DeleteFunc(slices.Clone(parts), func(p albumPart) bool { return slices.Contains(a.seen, p.msg) })
	slices.SortFunc(out, func(p, q albumPart) int { return cmp.Compare(p.msg, q.msg) })
	return out
}

// take files fresh parts: the images within the bounds are to be added, the rest
// is counted.
func (a *album) take(parts []albumPart) {
	for _, p := range parts {
		a.see(p)
		switch {
		case p.kind == partMoving:
			a.skips.moving++
		case p.kind == partOther:
			a.skips.foreign++
		case p.kind == partHeavy:
			a.skips.heavy++
		case len(a.images) == maxAlbumImages || a.bytes+p.size > maxAlbumBytes:
			a.skips.extra++
		default:
			a.images = append(a.images, p)
			a.bytes += p.size
		}
	}
	slices.SortFunc(a.images, func(p, q albumPart) int { return cmp.Compare(p.msg, q.msg) })
}

func (a *album) see(p albumPart) {
	if len(a.seen) < maxAlbumParts {
		a.seen = append(a.seen, p.msg)
	}
}

// captionEmoji is the first emoji caption of the parts, nil if there is none.
func captionEmoji(parts []albumPart) []string {
	for _, p := range parts {
		if len(p.emoji) > 0 {
			return p.emoji
		}
	}
	return nil
}

func hasImage(parts []albumPart) bool {
	return slices.ContainsFunc(parts, func(p albumPart) bool { return p.kind == partImage })
}

// isPicture reports a part that is a picture to the user, taken or not.
func isPicture(p albumPart) bool { return p.kind == partImage || p.kind == partHeavy }
