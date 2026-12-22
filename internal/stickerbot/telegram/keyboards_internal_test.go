package telegram

import (
	"context"
	"fmt"
	"math"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/tg"
	"github.com/alexe0110/most-app/internal/stickerbot"
)

// Every keyboard the bot draws: button texts fit their row (docs/texts.md) and
// callback data fits Telegram's 64 bytes.
func TestKeyboardsFit(t *testing.T) {
	tok := tg.NewToken()
	id := stickerbot.PackID("123e4567-e89b-12d3-a456-426614174000")
	long := strings.Repeat("Очень длинное название ", 3)
	packs := []stickerbot.Pack{
		{ID: id, Kind: stickerbot.KindStickers, Title: long, Name: "s_by_bot", Current: true},
		{ID: id, Kind: stickerbot.KindMosaic, Title: long, Name: "e_by_bot"},
	}
	from := listPage{stickerbot.KindMosaic, math.MaxInt} // the longest list page
	require.Len(t, cbRemoveYes+string(id)+from.data(), 64, "the longest data")
	short := func(s string) string { return s }
	kbs := []*models.InlineKeyboardMarkup{
		emojiKeyboard(tok),
		gridKeyboard(tok, stickerbot.Grids(800, 600)),
		gridKeyboard(tok, stickerbot.Grids(100, 2000)),
		packsKeyboard(stickerbot.PackPage{
			Kind: stickerbot.KindStickers, Number: math.MaxInt - 1, Prev: true, Next: true, Current: &packs[0], Packs: packs[1:], OtherKind: true,
		}, short),
		packsKeyboard(stickerbot.PackPage{
			Kind: stickerbot.KindMosaic, Number: math.MaxInt - 1, Prev: true, Next: true, Packs: packs[1:], OtherKind: true,
		}, short),
		packKeyboard(packs[0], from), packKeyboard(packs[1], from),
		packKeyboard(stickerbot.Pack{ID: id, Kind: stickerbot.KindStickers}, from),
		confirmRemoveKeyboard(id, from), toListKeyboard(from),
		mosaicFailKeyboard(tok, stickerbot.ErrMosaicLimit),
		oneButton(fmt.Sprintf(btnBuy, stickerbot.ProPrice), cbBuy),
		oneButton(fmt.Sprintf(btnExtend, stickerbot.ProPrice), cbBuy),
		oneButton(btnAddToMine, cbCopy+tok), oneButton(btnDelete, cbDelSticker+tok),
		titleCancelKeyboard(tok),
		oneButton(btnWipe, cbWipeAsk), wipeKeyboard(),
		receiptKeyboard(tok, make([]stickerbot.Receipt, stickerbot.MaxReceipts)), // the longest pick, the last index
		receiptKeyboard(tok, []stickerbot.Receipt{ // four-digit prices: a fifth digit needs a shorter label
			{Product: stickerbot.ProProduct, Amount: 9999}, {Product: "old_offer", Amount: 9999},
		}),
	}
	limits := map[int]int{1: 25, 2: 15, 3: 10, 4: 2}
	for _, kb := range kbs {
		for _, row := range kb.InlineKeyboard {
			for _, b := range row {
				require.LessOrEqual(t, utf8.RuneCountInString(b.Text), limits[len(row)], "%q in a row of %d", b.Text, len(row))
				require.LessOrEqual(t, len(b.CallbackData), 64, b.CallbackData)
				require.True(t, b.CallbackData != "" || b.URL != "", b.Text)
			}
		}
	}
}

func TestParseCallbackData(t *testing.T) {
	tok, e, ok := parseEmojiData("abc:7")
	require.True(t, ok)
	require.Equal(t, "abc", tok)
	require.Equal(t, stickerEmoji()[7], e)
	for _, bad := range []string{"abc", "abc:8", "abc:-1", "abc:x"} {
		_, _, ok := parseEmojiData(bad)
		require.False(t, ok, bad)
	}
	tok, g, ok := parseGridData("abc:10x5")
	require.True(t, ok)
	require.Equal(t, "abc", tok)
	require.Equal(t, stickerbot.Grid{Cols: 10, Rows: 5}, g)
	for _, bad := range []string{"abc", "abc:10", "abc:ax5", "abc:5xb"} {
		_, _, ok := parseGridData(bad)
		require.False(t, ok, bad)
	}
}

func TestParsePackButton(t *testing.T) {
	const id = "123e4567-e89b-12d3-a456-426614174000"
	tests := []struct {
		rest string
		want listPage // zero: refused
	}{
		{id, listPage{stickerbot.KindStickers, 1}},
		{id + ":s1", listPage{stickerbot.KindStickers, 1}},
		{id + ":m12", listPage{stickerbot.KindMosaic, 12}},
		{id + ":s9223372036854775807", listPage{stickerbot.KindStickers, math.MaxInt}},
		{id + ":", listPage{}},
		{id + ":1", listPage{}},
		{id + ":s", listPage{}},
		{id + ":x1", listPage{}},
		{id + ":s0", listPage{}},
		{id + ":s-1", listPage{}},
		{id + ":s+1", listPage{}},
		{id + ":m01", listPage{}},
		{id + ":s1x", listPage{}},
		{id + ":s1:m1", listPage{}},
		{id + ":s9223372036854775808", listPage{}},
	}
	for _, tt := range tests {
		t.Run(tt.rest, func(t *testing.T) {
			got, ok := parsePackButton(tt.rest)
			require.Equal(t, tt.want != listPage{}, ok)
			if ok {
				require.Equal(t, packButton{id, tt.want}, got)
			}
		})
	}
}

func TestMosaicMessage(t *testing.T) {
	text, ents := mosaicMessage(stickerbot.Grid{Cols: 2, Rows: 2}, []string{"a", "b", "c", "d"})
	require.Equal(t, "🧩🧩\n🧩🧩", text)
	var offsets []int
	for _, e := range ents {
		require.Equal(t, 2, e.Length)
		offsets = append(offsets, e.Offset)
	}
	require.Equal(t, []int{0, 2, 5, 7}, offsets)
	require.Equal(t, "d", ents[3].CustomEmojiID)
}

func TestExplain(t *testing.T) {
	require.Equal(t, "Telegram просит подождать 3 с. Попробуй чуть позже.",
		explain(fmt.Errorf("x: %w", &stickerbot.RateLimitedError{RetryAfter: 2500e6})).text)
	require.True(t, explain(stickerbot.ErrBadEmoji).retry)
	require.False(t, explain(stickerbot.ErrUnsupportedImage).retry)
	require.True(t, explain(fmt.Errorf("boom")).retry)
	require.False(t, known(fmt.Errorf("boom")))
	unconfirmed := fmt.Errorf("%w: %w", stickerbot.ErrUnconfirmed, &stickerbot.RateLimitedError{RetryAfter: 1e9})
	require.Equal(t, problem{textUnconfirmed, false}, explain(unconfirmed), "never offered as a retry")
	setUnconfirmed := fmt.Errorf("%w: %w", stickerbot.ErrSetUnconfirmed, context.DeadlineExceeded)
	require.Equal(t, problem{textSetUnconfirmed, false}, explain(setUnconfirmed))
}
