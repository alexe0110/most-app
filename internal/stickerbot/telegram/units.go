package telegram

import (
	"fmt"
	"time"

	"github.com/alexe0110/most-app/internal/platform/convert"
	"github.com/alexe0110/most-app/internal/platform/tg"
	"github.com/alexe0110/most-app/internal/stickerbot"
)

// The numbers of the texts, with their units. The limits come from the constants
// that enforce them, so a text cannot name another one. A non-breaking space
// keeps a unit on the line of its number.

func counted(n int, one, few, many string) string {
	return fmt.Sprintf("%d\u00a0%s", n, plural(n, one, few, many))
}

// limit is a number after «до» or «больше»: «64 символов», «61 символа».
func limit(n int, one, many string) string { return counted(n, one, many, many) }

// titleLimit is the longest title a user may type: «до 45 символов».
func titleLimit(chars int) string { return limit(chars, limitChar, limitChars) }

// textLimit is the longest text for a sticker: «до 40 символов».
func textLimit() string { return limit(stickerbot.MaxStickerText, limitChar, limitChars) }

// pixelLimit is the largest picture the bot reads.
func pixelLimit() string {
	return limit(convert.MaxPixels/1_000_000, limitMegapixel, limitMegapixels)
}

// fileLimit is the largest file Telegram lets the bot download.
func fileLimit() string { return megabytes(tg.MaxFileBytes) }

func megabytes(n int) string { return fmt.Sprintf("%d\u00a0%s", n>>20, unitMegabyte) }

// days is a period in whole days: «30 дней».
func days(d time.Duration) string {
	return counted(int(d/(24*time.Hour)), dayOne, dayFew, dayMany)
}

// waitText is how long to wait, after «подождать»: «5 секунд», «1 минуту», «8
// часов». It is rounded up: a user who comes back in time must not be early.
func waitText(d time.Duration) string {
	up := func(unit time.Duration) int { return int((d + unit - 1) / unit) }
	switch {
	case up(time.Second) < 60:
		return counted(max(1, up(time.Second)), secondOne, secondFew, secondMany)
	case up(time.Minute) < 60:
		return counted(up(time.Minute), minuteOne, minuteFew, minuteMany)
	}
	return counted(up(time.Hour), hourOne, hourFew, hourMany)
}
