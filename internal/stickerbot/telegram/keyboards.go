package telegram

import (
	"errors"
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
	cbRetryView   = "st:rv:"  // <tok>
	cbAdd         = "st:add:" // <tok>:<revision of the draft the button was drawn for>
	cbImageCancel = "st:x:"   // <tok>
	cbEmoji       = "st:e:"   // <tok>:<index in stickerEmoji>
	cbMosaic      = "st:m:"   // <tok>
	cbGrid        = "st:g:"   // <tok>:<cols>x<rows>
	cbBackEmoji   = "st:b:"   // <tok>
	cbCopy        = "st:cp:"  // <tok>
	cbDelSticker  = "st:del:" // <tok>
	cbPack        = "st:p:"   // <pack id><list page>
	cbMakeCur     = "st:cur:" // <pack id><list page>
	cbRemove      = "st:rm:"  // <pack id><list page>
	cbRemoveYes   = "st:rmy:" // <pack id><list page>
	cbList        = "st:list" // <list page>
	cbBuy         = "st:buy"
	cbTitleCancel = "st:tc" // :<tok>; without a token is an old button
	cbWipeAsk     = "st:wa"
	cbWipeYes     = "st:wy"
	cbWipeNo      = "st:wn"
	// cbFeedbackCancel cancels a support prompt or the payment picker.
	cbFeedbackCancel = "st:fbx"
	cbReceipt        = "st:ps:"  // <tok>:<index in the pick, or receiptNone>
	cbRename         = "st:rn:"  // <pack id><list page>
	cbRenameSave     = "st:rns:" // <tok>
	cbRenameCancel   = "st:rnx:" // <tok>
	cbCover          = "st:cv:"  // <pack id><list page>
	cbCoverRow       = "st:cvl:" // <pack id><list page>:<row>
	cbCoverTile      = "st:cvt:" // <pack id><list page>:<tile, row by row>
	cbCoverReset     = "st:cvr:" // <pack id><list page>
	cbCoverSticker   = "st:cvs:" // <tok>
	cbAlbumEmoji     = "st:ae:"  // <tok>:<index in stickerEmoji>
	cbAlbumCancel    = "st:ax:"  // <tok>
	cbAlbumStop      = "st:as:"  // <tok>
	cbAlbumRetry     = "st:ar:"  // <tok>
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
	return keyboard(append(emojiRows(cbEmoji+tok), []models.InlineKeyboardButton{button(btnMosaic, cbMosaic+tok)})...)
}

// albumKeyboard asks for the emoji of a whole album; links are the packs that
// have a part of it already.
func albumKeyboard(tok string, links [][]models.InlineKeyboardButton) *models.InlineKeyboardMarkup {
	rows := append(emojiRows(cbAlbumEmoji+tok), links...)
	return keyboard(append(rows, []models.InlineKeyboardButton{button(btnCancel, cbAlbumCancel+tok)})...)
}

// emojiRows are the offered emoji, four per row; data is the prefix and token.
func emojiRows(data string) [][]models.InlineKeyboardButton {
	emoji := stickerEmoji()
	var rows [][]models.InlineKeyboardButton
	for start := 0; start < len(emoji); start += 4 {
		var row []models.InlineKeyboardButton
		for i := start; i < start+4 && i < len(emoji); i++ {
			row = append(row, button(emoji[i], data+":"+strconv.Itoa(i)))
		}
		rows = append(rows, row)
	}
	return rows
}

// previewKeyboard is under the sticker shown before it is added, or under the
// text that stands for a preview Telegram did not take.
func previewKeyboard(tok string, d draft) *models.InlineKeyboardMarkup {
	var rows [][]models.InlineKeyboardButton
	if !d.photo {
		rows = append(rows, []models.InlineKeyboardButton{button(btnRetry, cbRetryView+tok)})
	}
	return keyboard(append(rows,
		[]models.InlineKeyboardButton{button(btnAdd, cbAdd+tok+":"+strconv.FormatUint(d.revision, 10))},
		[]models.InlineKeyboardButton{button(btnEmoji, cbBackEmoji+tok)},
		[]models.InlineKeyboardButton{button(btnCancel, cbImageCancel+tok)},
	)...)
}

// parseAddData reads "<tok>:<revision>" after cbAdd.
func parseAddData(rest string) (tok string, revision uint64, ok bool) {
	tok, rev, ok := strings.Cut(rest, ":")
	revision, err := strconv.ParseUint(rev, 10, 64)
	return tok, revision, ok && err == nil
}

// parseEmojiData reads "<tok>:<i>" after cbEmoji or cbAlbumEmoji.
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

// batchKeyboard opens each pack a batch touched and, with a token, offers the
// images that were not added once more.
func batchKeyboard(packs []stickerbot.BatchPack, short func(string) string, retry string) *models.InlineKeyboardMarkup {
	rows := packRows(packs, short)
	if retry != "" {
		rows = append(rows, []models.InlineKeyboardButton{button(btnRetry, cbAlbumRetry+retry)})
	}
	if rows == nil {
		return nil
	}
	return keyboard(rows...)
}

// packRows opens each pack a batch touched, except those deleted meanwhile.
func packRows(packs []stickerbot.BatchPack, short func(string) string) [][]models.InlineKeyboardButton {
	var rows [][]models.InlineKeyboardButton
	for _, p := range packs {
		if p.Gone {
			continue
		}
		label := btnOpenPack
		if len(packs) > 1 {
			const icon = "📦 "
			label = icon + cut(short(p.Pack.Title), maxPackButton-len([]rune(icon)))
		}
		rows = append(rows, []models.InlineKeyboardButton{urlButton(label, p.Pack.Link())})
	}
	return rows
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

// listPage names a page of /packs in callback data: ":<s|m><number>", numbers
// from 1. A pack's buttons carry the page they lead back to.
type listPage struct {
	kind   stickerbot.Kind
	number int
}

// firstPage is where /packs opens and where buttons without a page lead.
func firstPage() listPage { return listPage{stickerbot.KindStickers, 1} }

func (p listPage) data() string {
	if p.kind == stickerbot.KindMosaic {
		return ":m" + strconv.Itoa(p.number)
	}
	return ":s" + strconv.Itoa(p.number)
}

// parseListPage reads what data writes, and nothing else; "" is an old button.
func parseListPage(s string) (listPage, bool) {
	if s == "" {
		return firstPage(), true
	}
	p := listPage{kind: stickerbot.KindStickers}
	num, ok := strings.CutPrefix(s, ":s")
	if !ok {
		p.kind = stickerbot.KindMosaic
		num, _ = strings.CutPrefix(s, ":m")
	}
	p.number, _ = strconv.Atoi(num) // a bad number fails the comparison below
	return p, p.number > 0 && p.data() == s
}

// packButton is a pack's button: the pack and the page of /packs it came from.
type packButton struct {
	id   stickerbot.PackID
	from listPage
}

// parsePackButton reads "<pack id><list page>" after the button's prefix.
func parsePackButton(rest string) (packButton, bool) {
	id, _, _ := strings.Cut(rest, ":")
	from, ok := parseListPage(rest[len(id):])
	return packButton{stickerbot.PackID(id), from}, ok
}

// packsKeyboard lists a page's packs one per row, the current one first and
// marked, then the ways to the pages around it and to the other kind.
func packsKeyboard(page stickerbot.PackPage, short func(string) string) *models.InlineKeyboardMarkup {
	here := listPage{page.Kind, page.Number}
	ps := page.Packs
	if page.Current != nil {
		ps = append([]stickerbot.Pack{*page.Current}, ps...)
	}
	rows := make([][]models.InlineKeyboardButton, 0, len(ps)+2)
	for _, p := range ps {
		icon := "📦 "
		switch {
		case p.Current:
			icon = "✅ "
		case p.Kind == stickerbot.KindMosaic:
			icon = "🧩 "
		}
		label := icon + cut(short(p.Title), maxPackButton-len([]rune(icon)))
		rows = append(rows, []models.InlineKeyboardButton{button(label, cbPack+string(p.ID)+here.data())})
	}
	var turn []models.InlineKeyboardButton
	if page.Prev {
		turn = append(turn, button(btnBack, cbList+listPage{page.Kind, page.Number - 1}.data()))
	}
	if page.Next {
		turn = append(turn, button(btnNext, cbList+listPage{page.Kind, page.Number + 1}.data()))
	}
	if len(turn) > 0 {
		rows = append(rows, turn)
	}
	if page.OtherKind {
		other := button(btnMosaics, cbList+listPage{stickerbot.KindMosaic, 1}.data())
		if page.Kind == stickerbot.KindMosaic {
			other = button(btnStickers, cbList+firstPage().data())
		}
		rows = append(rows, []models.InlineKeyboardButton{other})
	}
	return keyboard(rows...)
}

// toListKeyboard leads back to the page of /packs the user came from.
func toListKeyboard(from listPage) *models.InlineKeyboardMarkup {
	return oneButton(btnToList, cbList+from.data())
}

// toPackKeyboard leads back to the pack's card.
func toPackKeyboard(btn packButton) *models.InlineKeyboardMarkup {
	return oneButton(btnToPack, cbPack+string(btn.id)+btn.from.data())
}

// packFailKeyboard leads on from a failed action on a pack: to its card, or to
// the list if the pack is gone.
func packFailKeyboard(btn packButton, err error) *models.InlineKeyboardMarkup {
	if errors.Is(err, stickerbot.ErrNotFound) || errors.Is(err, stickerbot.ErrSetGone) {
		return toListKeyboard(btn.from)
	}
	return toPackKeyboard(btn)
}

func renameKeyboard(tok string) *models.InlineKeyboardMarkup {
	return keyboard([]models.InlineKeyboardButton{button(btnSave, cbRenameSave+tok), button(btnCancel, cbRenameCancel+tok)})
}

// packKeyboard is the card of one pack opened from a page of /packs.
func packKeyboard(p stickerbot.Pack, from listPage) *models.InlineKeyboardMarkup {
	rows := openKeyboard(p).InlineKeyboard
	data := string(p.ID) + from.data()
	if p.Kind == stickerbot.KindStickers && !p.Current {
		rows = append(rows, []models.InlineKeyboardButton{button(btnMakeCur, cbMakeCur+data)})
	}
	rows = append(rows,
		[]models.InlineKeyboardButton{button(btnRename, cbRename+data)},
		[]models.InlineKeyboardButton{button(btnCover, cbCover+data)},
		[]models.InlineKeyboardButton{button(btnRemovePack, cbRemove+data)},
	)
	return keyboard(append(rows, toListKeyboard(from).InlineKeyboard...)...)
}

func confirmRemoveKeyboard(id stickerbot.PackID, from listPage) *models.InlineKeyboardMarkup {
	data := string(id) + from.data()
	return keyboard([]models.InlineKeyboardButton{
		button(btnRemoveYes, cbRemoveYes+data),
		button(btnCancel, cbPack+data),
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
