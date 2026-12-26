package telegram

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/platform/convert"
	"github.com/alexe0110/most-app/internal/toolsbot"
)

// The data of a button is "t:<code>:<token of the draft>", far below the 64 bytes
// Telegram allows.
const (
	cbPrefix = "t:"

	// Operations.
	codePDF      = "pdf"
	codeJPG      = "jpg"
	codeCompress = "c" // and the size in megabytes
	codeTurn     = "r" // and the degrees
	codeMerge    = "merge"
	codeInfo     = "info"
	codeClean    = "clean"

	// What asks for more before an operation, and the ways out.
	codeRotate = "rot"
	codeKeep   = "keep"
	codeDrop   = "drop"
	codeSize   = "size"
	codeCustom = "own"
	codeAsJPG  = "asjpg"
	codeAsPNG  = "aspng"
	codeBack   = "back"
	codeCancel = "x"
	codeAgain  = "again"

	// codeKeepIt leads to Most Files, to keep a result there. It has no token: it is
	// about its own message, so it lives as long as that.
	codeKeepIt = "files"
)

// stylePrimary marks the main action of a screen, at most one (docs/texts.md). It is a
// value of the Bot API, which the SDK does not name.
const stylePrimary = "primary"

// How wide a button of a pair may be; a wider one takes its own row.
const (
	buttonsInRow  = 2
	maxPairedText = 15
)

// compressTargets are the sizes to choose from, in megabytes: the same as in the
// quick menu of Most Files.
func compressTargets() []int { return []int{1, 2, 5} }

// rotations are the angles to choose from, clockwise.
func rotations() []int { return []int{90, 180, 270} }

// action is an operation with its settings.
type action struct {
	op       toolsbot.Operation
	maxBytes int                    // of a compressed image
	format   convert.Format         // of a compressed image
	degrees  int                    // to rotate a PDF by
	pages    toolsbot.PageSelection // of a PDF, typed by the user: no button names it
}

// code is the button of the action. A size typed by the user has none, and neither has
// compressing in PNG: they come out of steps.
func (a action) code() string {
	switch a.op {
	case toolsbot.OpPhotoPDF:
		return codePDF
	case toolsbot.OpWebPJPG:
		return codeJPG
	case toolsbot.OpPDFRotate:
		return codeTurn + strconv.Itoa(a.degrees)
	case toolsbot.OpPDFMerge:
		return codeMerge
	case toolsbot.OpFileInfo:
		return codeInfo
	case toolsbot.OpFileClean:
		return codeClean
	default:
		return codeCompress + strconv.Itoa(a.maxBytes>>20)
	}
}

// actionOf reads the code of a button. Whether the operation is allowed and suits
// the files is the service's business.
func actionOf(code string) (action, bool) {
	known := []action{
		{op: toolsbot.OpPhotoPDF}, {op: toolsbot.OpWebPJPG}, {op: toolsbot.OpPDFMerge},
		{op: toolsbot.OpFileInfo}, {op: toolsbot.OpFileClean},
	}
	for _, mb := range compressTargets() {
		known = append(known, action{op: toolsbot.OpCompress, maxBytes: mb << 20, format: convert.JPEG})
	}
	for _, degrees := range rotations() {
		known = append(known, action{op: toolsbot.OpPDFRotate, degrees: degrees})
	}
	for _, a := range known {
		if a.code() == code {
			return a, true
		}
	}
	return action{}, false
}

func button(text, code, token string) models.InlineKeyboardButton {
	return models.InlineKeyboardButton{Text: text, CallbackData: cbPrefix + code + ":" + token}
}

// menuKeyboard is the actions of a draft and the way out. Several files have one action.
func menuKeyboard(d draft, ops toolsbot.Operations) *models.InlineKeyboardMarkup {
	var rows [][]models.InlineKeyboardButton
	paired := false // the last row has room
	for _, c := range choicesFor(d.files, ops) {
		b, short := button(c.label, c.code, d.token), utf8.RuneCountInString(c.label) <= maxPairedText
		if len(d.files) > 1 {
			b.Style = stylePrimary
		}
		if paired && short {
			rows[len(rows)-1] = append(rows[len(rows)-1], b)
		} else {
			rows = append(rows, []models.InlineKeyboardButton{b})
		}
		paired = short && len(rows[len(rows)-1]) < buttonsInRow
	}
	rows = append(rows, []models.InlineKeyboardButton{button(btnCancel, codeCancel, d.token)})
	return &models.InlineKeyboardMarkup{InlineKeyboard: rows}
}

// rotateKeyboard is the angles with the ways back and out.
func rotateKeyboard(token string) *models.InlineKeyboardMarkup {
	var angles []models.InlineKeyboardButton
	for _, degrees := range rotations() {
		angles = append(angles, button(fmt.Sprintf(btnDegrees, strconv.Itoa(degrees)), action{op: toolsbot.OpPDFRotate, degrees: degrees}.code(), token))
	}
	kb := backKeyboard(token)
	kb.InlineKeyboard = append([][]models.InlineKeyboardButton{angles}, kb.InlineKeyboard...)
	return kb
}

// sizeKeyboard is the sizes that can change the image of the draft, with the ways back
// and out.
func sizeKeyboard(d draft) *models.InlineKeyboardMarkup {
	var rows [][]models.InlineKeyboardButton
	var sizes []models.InlineKeyboardButton
	for _, mb := range sizesFor(d.files[0]) {
		sizes = append(sizes, button(megabytes(mb<<20), action{op: toolsbot.OpCompress, maxBytes: mb << 20}.code(), d.token))
	}
	if len(sizes) > 0 {
		rows = append(rows, sizes)
	}
	rows = append(rows, []models.InlineKeyboardButton{button(btnCustomSize, codeCustom, d.token)})
	kb := backKeyboard(d.token)
	kb.InlineKeyboard = append(rows, kb.InlineKeyboard...)
	return kb
}

// formatKeyboard is the formats to compress a PNG in, with the ways back and out.
func formatKeyboard(token string) *models.InlineKeyboardMarkup {
	kb := backKeyboard(token)
	kb.InlineKeyboard = append([][]models.InlineKeyboardButton{
		{button(nameTypeJPG, codeAsJPG, token), button(nameTypePNG, codeAsPNG, token)},
	}, kb.InlineKeyboard...)
	return kb
}

// backKeyboard is the ways back and out.
func backKeyboard(token string) *models.InlineKeyboardMarkup {
	return &models.InlineKeyboardMarkup{InlineKeyboard: [][]models.InlineKeyboardButton{
		{button(btnBack, codeBack, token), button(btnCancel, codeCancel, token)},
	}}
}

// infoKeyboard goes under «О файле». Its way back sends the actions as a new message:
// the screen stays to be read.
func infoKeyboard(token string, cleanable bool) *models.InlineKeyboardMarkup {
	kb := oneButton(btnActions, codeAgain, token)
	if cleanable {
		kb.InlineKeyboard = append([][]models.InlineKeyboardButton{{button(btnClean, codeClean, token)}}, kb.InlineKeyboard...)
	}
	return kb
}

// resultKeyboard goes under a file: a repeat while its draft lives, token being "" if
// it does not, and the way to Most Files if there is one. It is nil with neither. No
// icons here: what sends files and changes keyboards has no fallback for them.
func (h *handlers) resultKeyboard(token string) *models.InlineKeyboardMarkup {
	var rows [][]models.InlineKeyboardButton
	if token != "" {
		rows = append(rows, []models.InlineKeyboardButton{button(btnAgain, codeAgain, token)})
	}
	if h.FilesBot != "" {
		rows = append(rows, []models.InlineKeyboardButton{button(btnToFiles, codeKeepIt, "")})
	}
	if len(rows) == 0 {
		return nil
	}
	return &models.InlineKeyboardMarkup{InlineKeyboard: rows}
}

func oneButton(text, code, token string) *models.InlineKeyboardMarkup {
	return &models.InlineKeyboardMarkup{InlineKeyboard: [][]models.InlineKeyboardButton{{button(text, code, token)}}}
}

// parseButton splits the data of a button; ok is false for one the bot does not
// make.
func parseButton(data string) (code, token string, ok bool) {
	rest, ours := strings.CutPrefix(data, cbPrefix)
	if !ours {
		return "", "", false
	}
	return strings.Cut(rest, ":")
}
