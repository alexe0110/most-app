package emoji

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/go-telegram/bot/models"
)

// Icon is a key of the Most Emoji pack.
type Icon int

// The keys.
const (
	// Kinds of documents.
	ID Icon = iota
	Certificate
	Shield
	Home
	Receipt
	Car
	Health
	Plane
	Study
	Work
	Other

	// Files and navigation.
	Folder
	Inbox
	File
	Photos
	Search
	Clip
	Send

	// The cloud, dates and support.
	Cloud
	Cal
	Bell
	Warn
	Help
	Sliders
	Chat
	Trash
)

// drawing is one icon as Telegram takes it.
type drawing struct {
	id    string // the custom emoji; a string, as the Bot API has it
	glyph string // the ordinary emoji shown where the custom one can't be
}

// pack is the published pack, https://t.me/addemoji/MostUI_by_most_stickers_bot.
// Nothing writes to it.
var pack = [...]drawing{
	ID:          {"5293983573882219663", "🪪"},
	Certificate: {"5291949065053973220", "📄"},
	Shield:      {"5292286902886510375", "🛡️"},
	Home:        {"5291794742584059460", "🏠"},
	Receipt:     {"5291928419146180640", "🧾"},
	Car:         {"5294398703946215022", "🚗"},
	Health:      {"5294424074318033089", "🩺"},
	Plane:       {"5294103631103047244", "✈️"},
	Study:       {"5291837756681536693", "🎓"},
	Work:        {"5292227675287498791", "💼"},
	Other:       {"5292206166091280777", "📁"},

	Folder: {"5294134670831694393", "📁"},
	Inbox:  {"5292127456520614714", "📥"},
	File:   {"5291809371242672117", "📄"},
	Photos: {"5294504562005160255", "🖼️"},
	Search: {"5291757127260482053", "🔍"},
	Clip:   {"5294236633355301191", "📎"},
	Send:   {"5294285883745281723", "📤"},

	Cloud:   {"5292227155596455030", "☁️"},
	Cal:     {"5291923445574053210", "📅"},
	Bell:    {"5292241917399049891", "🔔"},
	Warn:    {"5291859300237486639", "⚠️"},
	Help:    {"5291822595446976244", "❓"},
	Sliders: {"5294171671974953425", "⚙️"},
	Chat:    {"5292119523716017955", "💬"},
	Trash:   {"5291905917812520716", "🗑️"},
}

// Tag is the icon in the HTML text of a screen.
func (i Icon) Tag() string { return pack[i].tag() }

// On puts the icon on a button, whose text is the label without any emoji.
func (i Icon) On(btn models.InlineKeyboardButton) models.InlineKeyboardButton {
	return pack[i].on(btn)
}

func (d drawing) tag() string {
	if !d.custom() {
		return d.glyph
	}
	return fmt.Sprintf(`<tg-emoji emoji-id="%s">%s</tg-emoji>`, d.id, d.glyph)
}

func (d drawing) on(btn models.InlineKeyboardButton) models.InlineKeyboardButton {
	if !d.custom() {
		btn.Text = d.glyph + " " + btn.Text
		return btn
	}
	btn.IconCustomEmojiID = d.id
	return btn
}

// custom reports whether the id can be a custom emoji: Telegram refuses the
// whole message for one that is not a decimal number.
func (d drawing) custom() bool { return d.id != "" && strings.Trim(d.id, "0123456789") == "" }

// customTag matches what drawing.tag renders and keeps the glyph. A title or a
// query can't match, whatever it spells: escaped text has no "<".
var customTag = regexp.MustCompile(`<tg-emoji emoji-id="\d+">([^<]*)</tg-emoji>`)

// PlainForm is the screen with ordinary emoji in place of the custom ones; the
// given keyboard is left as it is.
func PlainForm(text string, kb *models.InlineKeyboardMarkup) (string, *models.InlineKeyboardMarkup) {
	return customTag.ReplaceAllString(text, "$1"), plainKeyboard(kb)
}

func plainKeyboard(kb *models.InlineKeyboardMarkup) *models.InlineKeyboardMarkup {
	if kb == nil {
		return nil
	}
	plain := *kb
	plain.InlineKeyboard = make([][]models.InlineKeyboardButton, len(kb.InlineKeyboard))
	for i, row := range kb.InlineKeyboard {
		plain.InlineKeyboard[i] = slices.Clone(row)
		for j, btn := range row {
			plain.InlineKeyboard[i][j] = plainButton(btn)
		}
	}
	return &plain
}

func plainButton(btn models.InlineKeyboardButton) models.InlineKeyboardButton {
	i := slices.IndexFunc(pack[:], func(d drawing) bool { return d.id == btn.IconCustomEmojiID })
	btn.IconCustomEmojiID = ""
	if i >= 0 {
		btn.Text = pack[i].glyph + " " + btn.Text
	}
	return btn
}

// hasCustom reports whether PlainForm would change the screen.
func hasCustom(text string, kb *models.InlineKeyboardMarkup) bool {
	if customTag.MatchString(text) {
		return true
	}
	return kb != nil && slices.ContainsFunc(kb.InlineKeyboard, func(row []models.InlineKeyboardButton) bool {
		return slices.ContainsFunc(row, func(btn models.InlineKeyboardButton) bool { return btn.IconCustomEmojiID != "" })
	})
}
