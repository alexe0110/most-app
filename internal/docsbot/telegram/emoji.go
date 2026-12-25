package telegram

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/docsbot"
)

// icon is a key of the Most Emoji pack.
type icon int

const (
	// The document categories, see categoryIcon.
	iconID icon = iota
	iconCertificate
	iconShield
	iconHome
	iconReceipt
	iconCar
	iconHealth
	iconPlane
	iconStudy
	iconWork
	iconOther

	// Files and navigation.
	iconFolder
	iconInbox
	iconFile
	iconPhotos
	iconSearch
	iconClip
	iconSend

	// The cloud, dates and support.
	iconCloud
	iconCal
	iconBell
	iconWarn
	iconHelp
	iconSliders
	iconChat
	iconPen
	iconTrash
)

// emoji is one icon as Telegram takes it.
type emoji struct {
	id    string // the custom emoji; a string, as the Bot API has it
	glyph string // the ordinary emoji shown where the custom one can't be
}

// mostEmoji is the published pack, https://t.me/addemoji/MostUI_by_most_stickers_bot.
// Nothing writes to it.
var mostEmoji = [...]emoji{
	iconID:          {"5293983573882219663", "🪪"},
	iconCertificate: {"5291949065053973220", "📄"},
	iconShield:      {"5292286902886510375", "🛡️"},
	iconHome:        {"5291794742584059460", "🏠"},
	iconReceipt:     {"5291928419146180640", "🧾"},
	iconCar:         {"5294398703946215022", "🚗"},
	iconHealth:      {"5294424074318033089", "🩺"},
	iconPlane:       {"5294103631103047244", "✈️"},
	iconStudy:       {"5291837756681536693", "🎓"},
	iconWork:        {"5292227675287498791", "💼"},
	iconOther:       {"5292206166091280777", "📁"},

	iconFolder: {"5294134670831694393", "📁"},
	iconInbox:  {"5292127456520614714", "📥"},
	iconFile:   {"5291809371242672117", "📄"},
	iconPhotos: {"5294504562005160255", "🖼️"},
	iconSearch: {"5291757127260482053", "🔍"},
	iconClip:   {"5294236633355301191", "📎"},
	iconSend:   {"5294285883745281723", "📤"},

	iconCloud:   {"5292227155596455030", "☁️"},
	iconCal:     {"5291923445574053210", "📅"},
	iconBell:    {"5292241917399049891", "🔔"},
	iconWarn:    {"5291859300237486639", "⚠️"},
	iconHelp:    {"5291822595446976244", "❓"},
	iconSliders: {"5294171671974953425", "⚙️"},
	iconChat:    {"5292119523716017955", "💬"},
	iconPen:     {"5293991669895572851", "✏️"},
	iconTrash:   {"5291905917812520716", "🗑️"},
}

// categoryIcon is the icon of a document category; one the bot does not know
// looks like «Другое», as its label does.
func categoryIcon(c docsbot.Category) icon {
	switch c {
	case docsbot.CatInbox:
		return iconInbox
	case docsbot.CatPassport:
		return iconID
	case docsbot.CatCertificates:
		return iconCertificate
	case docsbot.CatInsurance:
		return iconShield
	case docsbot.CatRealty:
		return iconHome
	case docsbot.CatReceipts:
		return iconReceipt
	case docsbot.CatAuto:
		return iconCar
	case docsbot.CatMedical:
		return iconHealth
	case docsbot.CatTravel:
		return iconPlane
	case docsbot.CatEducation:
		return iconStudy
	case docsbot.CatWork:
		return iconWork
	}
	return iconOther
}

// tag is the icon in the HTML text of a screen.
func (i icon) tag() string { return mostEmoji[i].tag() }

// on puts the icon on a button, whose text is the label without any emoji.
func (i icon) on(btn models.InlineKeyboardButton) models.InlineKeyboardButton {
	return mostEmoji[i].on(btn)
}

func (e emoji) tag() string {
	if !e.custom() {
		return e.glyph
	}
	return fmt.Sprintf(`<tg-emoji emoji-id="%s">%s</tg-emoji>`, e.id, e.glyph)
}

func (e emoji) on(btn models.InlineKeyboardButton) models.InlineKeyboardButton {
	if !e.custom() {
		btn.Text = e.glyph + " " + btn.Text
		return btn
	}
	btn.IconCustomEmojiID = e.id
	return btn
}

// custom reports whether the id can be a custom emoji: Telegram refuses the
// whole message for one that is not a decimal number.
func (e emoji) custom() bool { return e.id != "" && strings.Trim(e.id, "0123456789") == "" }

// emojiTag matches what emoji.tag renders and keeps the glyph. A title or a
// query can't match, whatever it spells: escaped text has no "<".
var emojiTag = regexp.MustCompile(`<tg-emoji emoji-id="\d+">([^<]*)</tg-emoji>`)

// plainForm is the screen with ordinary emoji in place of the custom ones; the
// given keyboard is left as it is.
func plainForm(text string, kb *models.InlineKeyboardMarkup) (string, *models.InlineKeyboardMarkup) {
	return emojiTag.ReplaceAllString(text, "$1"), plainKeyboard(kb)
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
	i := slices.IndexFunc(mostEmoji[:], func(e emoji) bool { return e.id == btn.IconCustomEmojiID })
	btn.IconCustomEmojiID = ""
	if i >= 0 {
		btn.Text = mostEmoji[i].glyph + " " + btn.Text
	}
	return btn
}

// hasCustomEmoji reports whether plainForm would change the screen.
func hasCustomEmoji(text string, kb *models.InlineKeyboardMarkup) bool {
	if emojiTag.MatchString(text) {
		return true
	}
	return kb != nil && slices.ContainsFunc(kb.InlineKeyboard, func(row []models.InlineKeyboardButton) bool {
		return slices.ContainsFunc(row, func(btn models.InlineKeyboardButton) bool { return btn.IconCustomEmojiID != "" })
	})
}
