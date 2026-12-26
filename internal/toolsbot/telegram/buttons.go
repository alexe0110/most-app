package telegram

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/go-telegram/bot/models"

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
	codeBack   = "back"
	codeCancel = "x"
	codeAgain  = "again"

	// codeKeepIt leads to Most Files, to keep a result there. It has no token: it is
	// about its own message, so it lives as long as that.
	codeKeepIt = "files"
)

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

func compressLabel(mb int) string { return fmt.Sprintf(btnCompress, megabytes(mb<<20)) }

// action is an operation with its settings.
type action struct {
	op       toolsbot.Operation
	maxBytes int                    // of a compressed image
	degrees  int                    // to rotate a PDF by
	pages    toolsbot.PageSelection // of a PDF, typed by the user: no button names it
}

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
		known = append(known, action{op: toolsbot.OpCompress, maxBytes: mb << 20})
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

// menuKeyboard is the actions of a draft and the way out.
func menuKeyboard(d draft, ops toolsbot.Operations) *models.InlineKeyboardMarkup {
	var rows [][]models.InlineKeyboardButton
	paired := false // the last row has room
	for _, c := range choicesFor(d.files, ops) {
		b, short := button(c.label, c.code, d.token), utf8.RuneCountInString(c.label) <= maxPairedText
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

// backKeyboard is the ways back to the actions and out.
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
// it does not, and the way to Most Files if there is one. It is nil with neither.
func (h *handlers) resultKeyboard(token string) *models.InlineKeyboardMarkup {
	var row []models.InlineKeyboardButton
	if token != "" {
		row = append(row, button(btnAgain, codeAgain, token))
	}
	if h.FilesBot != "" {
		row = append(row, button(btnToFiles, codeKeepIt, ""))
	}
	if len(row) == 0 {
		return nil
	}
	return &models.InlineKeyboardMarkup{InlineKeyboard: [][]models.InlineKeyboardButton{row}}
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
