package telegram

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/stickerbot"
)

// Callback data. Every button of the bot starts with cbPrefix; a draft (an
// image or a sticker waiting for the user's choice) is named by a token, a
// pack by its id. All of it fits Telegram's 64 bytes.
const (
	cbPrefix      = "st:"
	cbRetryEmoji  = "st:re:"  // <tok>
	cbEmoji       = "st:e:"   // <tok>:<index in stickerEmoji>
	cbMosaic      = "st:m:"   // <tok>
	cbGrid        = "st:g:"   // <tok>:<cols>x<rows>
	cbBackEmoji   = "st:b:"   // <tok>
	cbCopy        = "st:cp:"  // <tok>
	cbDelSticker  = "st:del:" // <tok>
	cbPack        = "st:p:"   // <pack id>
	cbMakeCur     = "st:cur:" // <pack id>
	cbRemove      = "st:rm:"  // <pack id>
	cbRemoveYes   = "st:rmy:" // <pack id>
	cbList        = "st:list"
	cbBuy         = "st:buy"
	cbTitleCancel = "st:tc" // :<tok>; without a token is an old button
	cbWipeAsk     = "st:wa"
	cbWipeYes     = "st:wy"
	cbWipeNo      = "st:wn"
	// cbFeedbackCancel cancels a support prompt or the payment picker.
	cbFeedbackCancel = "st:fbx"
	cbReceipt        = "st:ps:" // <tok>:<index in the pick, or receiptNone>
)

func button(text, data string) models.InlineKeyboardButton {
	return models.InlineKeyboardButton{Text: text, CallbackData: data}
}

func urlButton(text, url string) models.InlineKeyboardButton {
	return models.InlineKeyboardButton{Text: text, URL: url}
}

func keyboard(rows ...[]models.InlineKeyboardButton) *models.InlineKeyboardMarkup {
	return &models.InlineKeyboardMarkup{InlineKeyboard: rows}
}

func titleCancelKeyboard(tok string) *models.InlineKeyboardMarkup {
	return oneButton(btnCancel, cbTitleCancel+":"+tok)
}

// emojiKeyboard asks for the sticker's emoji and offers a mosaic instead.
func emojiKeyboard(tok string) *models.InlineKeyboardMarkup {
	emoji := stickerEmoji()
	var rows [][]models.InlineKeyboardButton
	for start := 0; start < len(emoji); start += 4 {
		var row []models.InlineKeyboardButton
		for i := start; i < start+4 && i < len(emoji); i++ {
			row = append(row, button(emoji[i], cbEmoji+tok+":"+strconv.Itoa(i)))
		}
		rows = append(rows, row)
	}
	rows = append(rows, []models.InlineKeyboardButton{button(btnMosaic, cbMosaic+tok)})
	return keyboard(rows...)
}

// parseEmojiData reads "<tok>:<i>" after cbEmoji.
func parseEmojiData(rest string) (string, string, bool) {
	tok, idx, ok := strings.Cut(rest, ":")
	i, err := strconv.Atoi(idx)
	emoji := stickerEmoji()
	if !ok || err != nil || i < 0 || i >= len(emoji) {
		return "", "", false
	}
	return tok, emoji[i], true
}

// gridKeyboard offers mosaic sizes, two per row.
func gridKeyboard(tok string, grids []stickerbot.Grid) *models.InlineKeyboardMarkup {
	var rows [][]models.InlineKeyboardButton
	for i, g := range grids {
		b := button(fmt.Sprintf("%s · %d", g, g.Tiles()), fmt.Sprintf("%s%s:%dx%d", cbGrid, tok, g.Cols, g.Rows))
		if i%2 == 0 {
			rows = append(rows, []models.InlineKeyboardButton{b})
		} else {
			rows[len(rows)-1] = append(rows[len(rows)-1], b)
		}
	}
	rows = append(rows, []models.InlineKeyboardButton{button(btnBack, cbBackEmoji+tok)})
	return keyboard(rows...)
}

// parseGridData reads "<tok>:<cols>x<rows>" after cbGrid.
func parseGridData(rest string) (string, stickerbot.Grid, bool) {
	tok, size, ok := strings.Cut(rest, ":")
	c, r, ok2 := strings.Cut(size, "x")
	cols, err1 := strconv.Atoi(c)
	rowsN, err2 := strconv.Atoi(r)
	if !ok || !ok2 || err1 != nil || err2 != nil {
		return "", stickerbot.Grid{}, false
	}
	return tok, stickerbot.Grid{Cols: cols, Rows: rowsN}, true
}

func openKeyboard(p stickerbot.Pack) *models.InlineKeyboardMarkup {
	label := btnOpenPack
	if p.Kind == stickerbot.KindMosaic {
		label = btnOpenSet
	}
	return keyboard([]models.InlineKeyboardButton{urlButton(label, p.Link())})
}

// maxPackButton keeps a pack's button on one line (docs/texts.md: 25).
const maxPackButton = 25

// packsKeyboard lists packs one per row, the current one marked.
func packsKeyboard(ps []stickerbot.Pack, short func(string) string) *models.InlineKeyboardMarkup {
	rows := make([][]models.InlineKeyboardButton, 0, len(ps))
	for _, p := range ps {
		icon := "📦 "
		switch {
		case p.Current:
			icon = "✅ "
		case p.Kind == stickerbot.KindMosaic:
			icon = "🧩 "
		}
		label := icon + cut(short(p.Title), maxPackButton-len([]rune(icon)))
		rows = append(rows, []models.InlineKeyboardButton{button(label, cbPack+string(p.ID))})
	}
	return keyboard(rows...)
}

// packKeyboard is the card of one pack.
func packKeyboard(p stickerbot.Pack) *models.InlineKeyboardMarkup {
	rows := openKeyboard(p).InlineKeyboard
	if p.Kind == stickerbot.KindStickers && !p.Current {
		rows = append(rows, []models.InlineKeyboardButton{button(btnMakeCur, cbMakeCur+string(p.ID))})
	}
	rows = append(rows,
		[]models.InlineKeyboardButton{button(btnRemovePack, cbRemove+string(p.ID))},
		[]models.InlineKeyboardButton{button(btnToList, cbList)},
	)
	return keyboard(rows...)
}

func confirmRemoveKeyboard(id stickerbot.PackID) *models.InlineKeyboardMarkup {
	return keyboard([]models.InlineKeyboardButton{
		button(btnRemoveYes, cbRemoveYes+string(id)),
		button(btnCancel, cbPack+string(id)),
	})
}

func wipeKeyboard() *models.InlineKeyboardMarkup {
	return keyboard([]models.InlineKeyboardButton{button(btnWipeYes, cbWipeYes), button(btnCancel, cbWipeNo)})
}

// cut shortens s to n characters with an ellipsis.
func cut(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

func oneButton(text, data string) *models.InlineKeyboardMarkup {
	return keyboard([]models.InlineKeyboardButton{button(text, data)})
}
