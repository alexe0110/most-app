package telegram

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/stickerbot"
)

func TestPlural(t *testing.T) {
	for n, want := range map[int]string{
		0: "картинок", 1: "картинка", 2: "картинки", 4: "картинки", 5: "картинок", 10: "картинок",
		11: "картинок", 12: "картинок", 14: "картинок", 21: "картинка", 22: "картинки", 111: "картинок",
	} {
		require.Equal(t, want, plural(n, imageOne, imageFew, imageMany), n)
	}
}

func TestAlbumTextsAgreeWithTheNumber(t *testing.T) {
	tests := []struct {
		n                   int
		ask, added, retried string
	}{
		{1, "1\u00a0картинка.", "1\u00a0стикер ", "1\u00a0картинку."},
		{2, "2\u00a0картинки.", "2\u00a0стикера ", "2\u00a0картинки."},
		{5, "5\u00a0картинок.", "5\u00a0стикеров ", "5\u00a0картинок."},
		{10, "10\u00a0картинок.", "10\u00a0стикеров ", "10\u00a0картинок."},
	}
	for _, tt := range tests {
		items := make([]stickerbot.BatchItem, tt.n)
		for i := range items {
			items[i].Outcome = stickerbot.BatchAdded
		}
		r := batchReport{
			res:   stickerbot.BatchResult{Items: items, Packs: []stickerbot.BatchPack{{Added: tt.n}}},
			retry: tt.n, short: func(s string) string { return s },
		}
		require.Contains(t, askText(tt.n), tt.ask)
		require.Contains(t, r.head(), "Добавил "+tt.added)
		require.Contains(t, r.again(), tt.retried)
	}
}

// The longest result, ten packs with the longest titles, fits one message;
// Telegram counts its 4096 in UTF-16 units.
func TestLongestAlbumReportFits(t *testing.T) {
	title := strings.Repeat("😀", stickerbot.MaxTitleLen)
	skips := albumSkips{foreign: 90, heavy: 90, extra: 90}
	for _, added := range []int{maxAlbumImages, maxAlbumImages - 1} {
		res := stickerbot.BatchResult{Items: make([]stickerbot.BatchItem, maxAlbumImages)}
		for i := range added {
			res.Items[i].Outcome = stickerbot.BatchAdded
			res.Packs = append(res.Packs, stickerbot.BatchPack{Pack: stickerbot.Pack{Title: title}, Added: 1, New: true})
		}
		if added < maxAlbumImages {
			res.Items[added] = stickerbot.BatchItem{Outcome: stickerbot.BatchUncertain, Err: fmt.Errorf("x: %w", stickerbot.ErrSetUnconfirmed)}
			res.Halt = errors.New("x")
		}
		text := batchReport{res: res, notes: skipText(skips), short: func(s string) string { return s }}.text()

		require.LessOrEqual(t, len(utf16.Encode([]rune(text))), 4096, "%d packs", added)
		require.Equal(t, added, strings.Count(text, "• «"))
	}
}
