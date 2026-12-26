package telegram

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/toolsbot"
)

// The data of a button is "t:<code>:<token of the draft>", far below the 64 bytes
// Telegram allows.
const (
	cbPrefix = "t:"

	codePDF      = "pdf"
	codeJPG      = "jpg"
	codeCompress = "c" // and the size in megabytes
	codeCancel   = "x"
	codeAgain    = "again"
)

const buttonsInRow = 2

// compressTargets are the sizes to choose from, in megabytes: the same as in the
// quick menu of Most Files.
func compressTargets() []int { return []int{1, 2, 5} }

// action is what a button does with the draft.
type action struct {
	op       toolsbot.Operation
	maxBytes int // of a compressed image
}

func (a action) code() string {
	switch a.op {
	case toolsbot.OpPhotoPDF:
		return codePDF
	case toolsbot.OpWebPJPG:
		return codeJPG
	default:
		return codeCompress + strconv.Itoa(a.maxBytes>>20)
	}
}

// actionOf reads the code of a button. Whether the operation is allowed and suits
// the files is the service's business.
func actionOf(code string) (action, bool) {
	known := []action{{op: toolsbot.OpPhotoPDF}, {op: toolsbot.OpWebPJPG}}
	for _, mb := range compressTargets() {
		known = append(known, action{op: toolsbot.OpCompress, maxBytes: mb << 20})
	}
	for _, a := range known {
		if a.code() == code {
			return a, true
		}
	}
	return action{}, false
}

// actionsFor lists what can be done with the images: only allowed operations, and
// for a single image only those that can change it. A size it already fits is not
// offered; when Telegram did not declare the size, all are.
func actionsFor(images []image, ops toolsbot.Operations) []action {
	var out []action
	if ops.Has(toolsbot.OpPhotoPDF) {
		out = append(out, action{op: toolsbot.OpPhotoPDF})
	}
	if len(images) != 1 {
		return out
	}
	img := images[0]
	if img.webp && ops.Has(toolsbot.OpWebPJPG) {
		out = append(out, action{op: toolsbot.OpWebPJPG})
	}
	if ops.Has(toolsbot.OpCompress) {
		for _, mb := range compressTargets() {
			if img.size == 0 || img.size > int64(mb)<<20 {
				out = append(out, action{op: toolsbot.OpCompress, maxBytes: mb << 20})
			}
		}
	}
	return out
}

// label is the text of the action's button; many: the draft has several images.
func (a action) label(many bool) string {
	switch {
	case a.op == toolsbot.OpCompress:
		return fmt.Sprintf(btnCompress, megabytes(a.maxBytes))
	case a.op == toolsbot.OpWebPJPG:
		return btnJPG
	case many:
		return btnBuildPDF
	}
	return btnPDF
}

func button(text, code, token string) models.InlineKeyboardButton {
	return models.InlineKeyboardButton{Text: text, CallbackData: cbPrefix + code + ":" + token}
}

// menuKeyboard is the actions of a draft and the way out.
func menuKeyboard(d draft, ops toolsbot.Operations) *models.InlineKeyboardMarkup {
	var rows [][]models.InlineKeyboardButton
	var row []models.InlineKeyboardButton
	for _, a := range actionsFor(d.images, ops) {
		row = append(row, button(a.label(len(d.images) > 1), a.code(), d.token))
		if len(row) == buttonsInRow {
			rows, row = append(rows, row), nil
		}
	}
	if len(row) > 0 {
		rows = append(rows, row)
	}
	rows = append(rows, []models.InlineKeyboardButton{button(btnCancel, codeCancel, d.token)})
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
