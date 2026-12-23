package telegram

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/alexe0110/most-app/internal/stickerbot"
)

// plural picks the Russian noun form for n: one (1, 21), few (2-4, 22-24) or
// many (0, 5-20). A copy of Most Files' helper: the bots do not import each other.
func plural(n int, one, few, many string) string {
	switch {
	case n%100 >= 11 && n%100 <= 14:
		return many
	case n%10 == 1:
		return one
	case n%10 >= 2 && n%10 <= 4:
		return few
	}
	return many
}

func askText(images int) string {
	return fmt.Sprintf(textAlbumAsk, images, plural(images, imageOne, imageFew, imageMany))
}

func progressText(n, total int) string { return fmt.Sprintf(textBatchWork, n, total) }

// skipText names the parts of an album that were not taken, "" if all were.
func skipText(s albumSkips) string {
	var lines []string
	if n := s.foreign + s.moving; n > 0 {
		lines = append(lines, fmt.Sprintf(textSkipForeign, n))
	}
	if s.heavy > 0 {
		lines = append(lines, fmt.Sprintf(textSkipHeavy, fileLimit(), s.heavy))
	}
	if s.extra > 0 {
		lines = append(lines, fmt.Sprintf(textSkipExtra, limit(maxAlbumImages, limitImage, limitImages), megabytes(maxAlbumBytes), s.extra))
	}
	return strings.Join(lines, "\n")
}

// noImageText answers an album with nothing to make a sticker of, in the words
// for a single message of the kind.
func noImageText(s albumSkips) string {
	switch {
	case s.heavy > 0 || s.extra > 0:
		return skipText(s)
	case s.moving > 0 && s.foreign == 0:
		return textAnimated
	}
	return textNotImage
}

// batchReport is the result of a batch in words. It names only what the batch
// knows: an image without a clear answer is neither added nor failed.
type batchReport struct {
	res   stickerbot.BatchResult
	notes string // about parts of the album that were not taken
	rest  bool   // res is about what an earlier batch left, whose result is above
	retry int    // images behind «Повторить», 0: no button
	short func(title string) string
}

func (r batchReport) text() string {
	why := strings.Join(nonEmpty(r.failures(), r.unstarted()), "\n")
	about := ""
	if r.rest {
		about = fmt.Sprintf(textBatchRest, len(r.res.Items))
	}
	return strings.Join(nonEmpty(about, r.head(), r.unsure(), why, r.notes, r.again()), "\n\n")
}

// head is how many images were added and to which packs.
func (r batchReport) head() string {
	added, total := r.res.Count(stickerbot.BatchAdded), len(r.res.Items)
	unsure := r.res.Count(stickerbot.BatchUncertain) > 0
	var text string
	switch {
	case added == 0 && unsure:
		return ""
	case added == 0 && r.rest:
		return textBatchNoneRest
	case added == 0:
		return textBatchNone
	case added == total:
		text = fmt.Sprintf(textBatchAll, added, plural(added, addedOne, addedFew, addedMany))
	case unsure:
		text = fmt.Sprintf(textBatchSure, added, total)
	default:
		text = fmt.Sprintf(textBatchPart, added, total)
	}
	if len(r.res.Packs) == 1 {
		in := textBatchInPack
		if r.res.Packs[0].Gone {
			in = textBatchInPackGone
		}
		text += fmt.Sprintf(in, r.short(r.res.Packs[0].Pack.Title))
	} else {
		text += ":"
		for _, p := range r.res.Packs {
			line := textBatchPack
			if p.Gone {
				line = textBatchPackGone
			}
			text += "\n" + fmt.Sprintf(line, r.short(p.Pack.Title), p.Added)
		}
	}
	for _, p := range r.res.Packs {
		if p.New && !p.Gone {
			text += "\n" + fmt.Sprintf(textBatchNew, r.short(p.Pack.Title))
		}
	}
	return text
}

func (r batchReport) unsure() string {
	for _, i := range r.res.Items {
		switch {
		case i.Outcome != stickerbot.BatchUncertain:
		case errors.Is(i.Err, stickerbot.ErrSetUnconfirmed):
			return textBatchUnsureSet
		default:
			return textBatchUnsure
		}
	}
	return ""
}

// failures is a line per reason, with the number of images.
func (r batchReport) failures() string {
	var read, huge, heavy, other int
	for _, i := range r.res.Items {
		switch {
		case i.Outcome != stickerbot.BatchFailed:
		case errors.Is(i.Err, stickerbot.ErrUnsupportedImage):
			read++
		case errors.Is(i.Err, stickerbot.ErrImageTooLarge):
			huge++
		case errors.Is(i.Err, stickerbot.ErrFileTooLarge):
			heavy++
		default:
			other++
		}
	}
	var lines []string
	if read > 0 {
		lines = append(lines, fmt.Sprintf(textFailRead, read))
	}
	if huge > 0 {
		lines = append(lines, fmt.Sprintf(textFailBig, pixelLimit(), huge))
	}
	if heavy > 0 {
		lines = append(lines, fmt.Sprintf(textFailBig, fileLimit(), heavy))
	}
	if other > 0 {
		lines = append(lines, fmt.Sprintf(textFailOther, other))
	}
	return strings.Join(lines, "\n")
}

func (r batchReport) unstarted() string {
	n := r.res.Count(stickerbot.BatchNotStarted)
	if n == 0 {
		return ""
	}
	text := fmt.Sprintf(textBatchLeft, n)
	if why := haltText(r.res.Halt); why != "" {
		text += " " + why
	}
	return text
}

// haltText is why a batch ended before its last image, "" if the report says so
// elsewhere.
func haltText(err error) string {
	switch {
	case errors.Is(err, stickerbot.ErrUnconfirmed), errors.Is(err, stickerbot.ErrSetUnconfirmed):
		return ""
	case errors.Is(err, stickerbot.ErrBatchStopped):
		return textHaltStopped
	case errors.Is(err, stickerbot.ErrBatchTime):
		return textHaltTime
	case errors.Is(err, stickerbot.ErrBatchQueue):
		return textHaltQueue
	case errors.Is(err, stickerbot.ErrBadEmoji):
		return textHaltEmoji
	case errors.Is(err, stickerbot.ErrBatchBroken), errors.Is(err, context.Canceled):
		return textHaltBroken
	}
	return explain(err).text // a busy bot or Telegram's pause
}

// again is what may be tried once more: by the button or, if a new set may
// already exist, by hand after a look at /packs.
func (r batchReport) again() string {
	if errors.Is(r.res.Halt, stickerbot.ErrSetUnconfirmed) {
		n := 0
		for _, i := range r.res.Items {
			if i.Retry() {
				n++
			}
		}
		if n == 0 {
			return ""
		}
		return fmt.Sprintf(textBatchResend, n, plural(n, retriedOne, retriedFew, retriedMany))
	}
	if r.retry == 0 {
		return ""
	}
	text := fmt.Sprintf(textBatchRetry, r.retry, plural(r.retry, retriedOne, retriedFew, retriedMany))
	if r.unsure() != "" {
		text += textBatchUnsaid
	}
	return text
}

func nonEmpty(texts ...string) []string {
	var out []string
	for _, t := range texts {
		if t != "" {
			out = append(out, t)
		}
	}
	return out
}
