package telegram

import (
	"context"
	"fmt"
	"math"
	"strings"
	"testing"
	"unicode/utf16"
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
	btn := packButton{id, from}
	onSale := stickerbot.NewService(stickerbot.Ports{}, "", stickerbot.Titles{}, stickerbot.WithMosaicSales(true)).MosaicOffers()
	onSale = append(onSale, stickerbot.ProOffer())
	kbs := []*models.InlineKeyboardMarkup{
		emojiKeyboard(tok), albumKeyboard(tok, packRows([]stickerbot.BatchPack{{Pack: packs[0]}, {Pack: packs[1]}}, short)), oneButton(btnStop, cbAlbumStop+tok),
		batchKeyboard([]stickerbot.BatchPack{{Pack: packs[0]}}, short, tok),
		batchKeyboard([]stickerbot.BatchPack{{Pack: packs[0]}, {Pack: packs[1]}}, short, tok),
		previewKeyboard(tok, draft{revision: math.MaxUint64}), // the longest «Add» data
		styleKeyboard(tok, draft{cutOut: true}), textKeyboard(tok),
		styleKeyboard(tok, draft{cutOut: true, style: stickerbot.Style{Outline: stickerbot.OutlineThin, Text: "Мяу"}}),
		styleKeyboard(tok, draft{cutOut: true, style: stickerbot.Style{Outline: stickerbot.OutlineThick, Text: "Мяу", Lettering: stickerbot.LetteringPlate}}),
		draftKeyboard(tok, draft{image: true}), draftKeyboard(tok, draft{image: true, stage: stageCaption}), draftKeyboard(tok, draft{undo: true}),
		mosaicKeyboard(tok, draft{revision: math.MaxUint64, grid: stickerbot.Grid{Cols: 5, Rows: 4}, grids: stickerbot.Grids(800, 600), takes: stickerbot.UsePaid}, nil), // the longest data
		mosaicKeyboard(tok, draft{photo: mosaicPhoto, grid: stickerbot.Grid{Cols: 1, Rows: 8}, grids: stickerbot.Grids(100, 2000), takes: stickerbot.UseFree}, nil),
		mosaicKeyboard(tok, draft{photo: mosaicPhoto, grid: stickerbot.Grid{Cols: 2, Rows: 4}, grids: []stickerbot.Grid{{Cols: 10, Rows: 5}, {Cols: 5, Rows: 10}, {Cols: 10, Rows: 4}}}, onSale), // the widest grids; nothing left
		packsKeyboard(stickerbot.PackPage{
			Kind: stickerbot.KindStickers, Number: math.MaxInt - 1, Prev: true, Next: true, Current: &packs[0], Packs: packs[1:], OtherKind: true,
		}, short),
		packsKeyboard(stickerbot.PackPage{
			Kind: stickerbot.KindMosaic, Number: math.MaxInt - 1, Prev: true, Next: true, Packs: packs[1:], OtherKind: true,
		}, short),
		packKeyboard(packs[0], from), packKeyboard(packs[1], from),
		packKeyboard(stickerbot.Pack{ID: id, Kind: stickerbot.KindStickers}, from),
		confirmRemoveKeyboard(id, from), toListKeyboard(from),
		mosaicFailKeyboard(tok, draft{}, true), mosaicFailKeyboard(tok, draft{grid: stickerbot.Grid{Cols: 10, Rows: 5}}, true),
		mosaicFailKeyboard(tok, draft{}, false), oneButton(btnToMosaic, cbGrid+gridData(tok, stickerbot.Grid{Cols: 10, Rows: 5})+gridBelow),
		keyboard(offerRows(onSale, stickerbot.EntryCommand)...),
		oneButton(fmt.Sprintf(btnExtend, stickerbot.ProPrice), buyData(stickerbot.ProProduct, stickerbot.EntryCommand)),
		oneButton(btnAddToMine, cbCopy+tok), oneButton(btnDelete, cbDelSticker+tok),
		titleCancelKeyboard(tok),
		oneButton(btnWipe, cbWipeAsk), wipeKeyboard(stickerbot.Losses{}),
		wipeKeyboard(stickerbot.Losses{ProUntil: 1<<40 - 1, PaidLeft: math.MaxInt32, Pending: math.MaxInt32}),
		toPackKeyboard(btn), renameKeyboard(tok), draftKeyboard(tok, draft{setName: "s_by_bot", cover: true}),
		coverResetKeyboard(btn), coverFailKeyboard(btn, cbCoverReset+string(id)+from.data(), stickerbot.ErrCoverUnconfirmed),
		keyboard(coverNumbers(cbCoverRow, btn, stickerbot.MaxMosaicSide, 0)...),
		keyboard(coverNumbers(cbCoverTile, btn, stickerbot.MaxMosaicSide, stickerbot.MaxMosaicTiles-stickerbot.MaxMosaicSide)...),
		receiptKeyboard(tok, make([]stickerbot.Receipt, stickerbot.MaxReceipts)), // the longest pick, the last index
		receiptKeyboard(tok, []stickerbot.Receipt{ // four-digit prices: a fifth digit needs a shorter label
			{Product: stickerbot.ProProduct, Amount: 9999}, {Product: "old_offer", Amount: 9999},
			{Product: stickerbot.MosaicPackProduct, Amount: 999, Units: 5}, // three-digit ones
		}),
	}
	limits := map[int]int{1: 25, 2: 15, 3: 10, 4: 2, coverRowLen: 2}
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

// callback takes the first prefix that matches, so none may begin with another.
func TestRoutesDoNotShadow(t *testing.T) {
	routes := (&handlers{}).routes()
	for i, a := range routes {
		require.True(t, strings.HasPrefix(a.prefix, cbPrefix), a.prefix)
		for j, b := range routes {
			require.False(t, i != j && strings.HasPrefix(a.prefix, b.prefix), "%q is handled as %q", a.prefix, b.prefix)
		}
	}
}

func TestCoverScreen(t *testing.T) {
	btn := packButton{"p", listPage{stickerbot.KindMosaic, 2}}
	end := []string{"st:cvr:p:m2", "st:p:p:m2"}
	tests := []struct {
		name  string
		pack  stickerbot.Pack
		text  string
		first string // the first number's data
		rows  []int  // numbers per keyboard row
	}{
		{"stickers", stickerbot.Pack{Kind: stickerbot.KindStickers}, "Пришли сюда стикер", "", nil},
		{"rows", stickerbot.Pack{Kind: stickerbot.KindMosaic, Grid: stickerbot.Grid{Cols: 7, Rows: 7}}, "Выбери строку", "st:cvl:p:m2:1", []int{5, 2}},
		{"ten rows", stickerbot.Pack{Kind: stickerbot.KindMosaic, Grid: stickerbot.Grid{Cols: 5, Rows: 10}}, "Выбери строку", "st:cvl:p:m2:1", []int{5, 5}},
		{"one row", stickerbot.Pack{Kind: stickerbot.KindMosaic, Grid: stickerbot.Grid{Cols: 6, Rows: 1}}, "Выбери столбец", "st:cvt:p:m2:1", []int{5, 1}},
		{"one column", stickerbot.Pack{Kind: stickerbot.KindMosaic, Grid: stickerbot.Grid{Cols: 1, Rows: 4}}, "Выбери строку", "st:cvt:p:m2:1", []int{4}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			text, kb := coverScreen(tt.pack, btn)
			require.Contains(t, text, tt.text)
			var rows []int
			var tail []string
			for _, row := range kb.InlineKeyboard {
				if row[0].Text == btnCoverReset || row[0].Text == btnToPack {
					tail = append(tail, row[0].CallbackData)
				} else {
					rows = append(rows, len(row))
				}
			}
			require.Equal(t, tt.rows, rows)
			require.Equal(t, end, tail)
			if tt.first != "" {
				require.Equal(t, tt.first, kb.InlineKeyboard[0][0].CallbackData)
			}
		})
	}
}

func TestParseCoverButton(t *testing.T) {
	btn, n, ok := parseCoverButton("p:m12:50")
	require.True(t, ok)
	require.Equal(t, packButton{"p", listPage{stickerbot.KindMosaic, 12}}, btn)
	require.Equal(t, 50, n)
	for _, bad := range []string{"", "p", "p:m1", "p:m1:", "p:m1:0", "p:m1:-1", "p:m1:+1", "p:m1:01", "p:m1:x", "p:x:1", "p:m0:1", "p:m1:1:1", "p:m1:99999999999999999999"} {
		_, _, ok := parseCoverButton(bad)
		require.False(t, ok, bad)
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
	tok, revision, ok := parseRevisionData(revisionData("abc", draft{revision: 12}))
	require.True(t, ok)
	require.Equal(t, "abc", tok)
	require.Equal(t, uint64(12), revision)
	for _, bad := range []string{"abc", "abc:", "abc:-1", "abc:x"} {
		_, _, ok := parseRevisionData(bad)
		require.False(t, ok, bad)
	}
	tok, g, ok := parseGridData("abc:10x5")
	require.True(t, ok)
	require.Equal(t, "abc", tok)
	require.Equal(t, stickerbot.Grid{Cols: 10, Rows: 5}, g)
	for _, bad := range []string{"abc", "abc:10", "abc:ax5", "abc:5xb", "abc:11x1", "abc:0x0", "abc:-2x-2", "abc:1x1"} {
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
	units := utf16.Encode([]rune(text))
	for _, e := range ents { // as Telegram reads the offsets
		require.Equal(t, stickerbot.MosaicEmoji, string(utf16.Decode(units[e.Offset:e.Offset+e.Length])))
	}
}

func TestHasEmoji(t *testing.T) {
	custom := func(offset int, id string) models.MessageEntity {
		return models.MessageEntity{Type: models.MessageEntityTypeCustomEmoji, Offset: offset, Length: 2, CustomEmojiID: id}
	}
	tests := []struct {
		name string
		kept []models.MessageEntity
		want bool
	}{
		{"all", []models.MessageEntity{custom(0, "a"), custom(2, "b")}, true},
		{"all, listed out of order", []models.MessageEntity{custom(2, "b"), custom(0, "a")}, true},
		{"all and one of another kind", []models.MessageEntity{{Type: models.MessageEntityTypeBold}, custom(0, "a"), custom(2, "b")}, true},
		{"none", nil, false},
		{"one dropped", []models.MessageEntity{custom(0, "a")}, false},
		{"another id", []models.MessageEntity{custom(0, "a"), custom(2, "x")}, false},
		{"swapped", []models.MessageEntity{custom(0, "b"), custom(2, "a")}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, hasEmoji(tt.kept, []string{"a", "b"}))
		})
	}
}

func TestExplain(t *testing.T) {
	require.Equal(t, "Telegram просит подождать 3\u00a0секунды. Потом попробуй ещё раз.",
		explain(fmt.Errorf("x: %w", &stickerbot.RateLimitedError{RetryAfter: 2500e6})).text)
	require.True(t, explain(stickerbot.ErrBadEmoji).retry)
	require.Equal(t, "Мозаику не сделал: бесплатные закончились, 3 за 30\u00a0дней. Как делать ещё — смотри в /pro.", explain(stickerbot.ErrMosaicLimit).text)
	require.Equal(t, problem{textMosaicUnasked, false}, explain(stickerbot.ErrTermsChanged))
	require.False(t, explain(stickerbot.ErrUnsupportedImage).retry)
	require.True(t, explain(fmt.Errorf("boom")).retry)
	require.False(t, known(fmt.Errorf("boom")))
	require.True(t, known(fmt.Errorf("x: %w", stickerbot.ErrNotFound)))
	unconfirmed := fmt.Errorf("%w: %w", stickerbot.ErrUnconfirmed, &stickerbot.RateLimitedError{RetryAfter: 1e9})
	require.Equal(t, problem{textUnconfirmed, false}, explain(unconfirmed), "never offered as a retry")
	deleteUnconfirmed := fmt.Errorf("%w: %w", stickerbot.ErrDeleteUnconfirmed, context.DeadlineExceeded)
	require.Equal(t, problem{textDeleteUnconfirmed, false}, explain(deleteUnconfirmed))
	require.True(t, explain(fmt.Errorf("%w: %w", stickerbot.ErrCoverUnconfirmed, context.DeadlineExceeded)).retry)
	require.True(t, explain(stickerbot.ErrCoverRejected).retry)
	require.False(t, explain(stickerbot.ErrSetChanged).retry)
	require.False(t, explain(stickerbot.ErrTitleRejected).retry)
	require.Equal(t, problem{textTextNoRoom, false}, explain(fmt.Errorf("x: %w", stickerbot.ErrTextDoesNotFit)))
	require.True(t, known(&stickerbot.MissingGlyphsError{Runes: []rune("🔥")}))
	setUnconfirmed := fmt.Errorf("%w: %w", stickerbot.ErrSetUnconfirmed, context.DeadlineExceeded)
	require.Equal(t, problem{textSetUnconfirmed, false}, explain(setUnconfirmed))
	require.Equal(t, problem{textMosaicPending, false}, explain(fmt.Errorf("%w: %w", stickerbot.ErrMosaicPending, setUnconfirmed)))
	userGone := fmt.Errorf("%w: %w", stickerbot.ErrUseGone, stickerbot.ErrNotFound)
	require.Equal(t, problem{textDraftGone, false}, explain(userGone), "the picture is needed again, no pack is missing")
}
