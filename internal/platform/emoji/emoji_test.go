package emoji

import (
	"html"
	"regexp"
	"testing"

	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"
)

func TestPack_everyIconIsComplete(t *testing.T) {
	require.Len(t, pack, 26)
	decimal := regexp.MustCompile(`^[1-9]\d+$`)
	seen := map[string]int{}
	for i, e := range pack {
		require.Regexp(t, decimal, e.id, "icon %d", i)
		require.True(t, e.custom(), "icon %d", i)
		require.NotEmpty(t, e.glyph, "icon %d", i)
		require.Equal(t, html.EscapeString(e.glyph), e.glyph, "icon %d goes into HTML as it is", i)
		require.NotContains(t, seen, e.id, "icon %d repeats an id", i)
		seen[e.id] = i
	}
}

func TestDrawing_idThatIsNoNumberIsDrawnAsGlyph(t *testing.T) {
	button := models.InlineKeyboardButton{Text: "Сроки", CallbackData: "d:rmu"}
	plain := models.InlineKeyboardButton{Text: "🔔 Сроки", CallbackData: "d:rmu"}
	tests := []struct {
		name, id   string
		wantTag    string
		wantButton models.InlineKeyboardButton
	}{
		{"decimal", "5292241917399049891", `<tg-emoji emoji-id="5292241917399049891">🔔</tg-emoji>`,
			models.InlineKeyboardButton{Text: "Сроки", CallbackData: "d:rmu", IconCustomEmojiID: "5292241917399049891"}},
		{"empty", "", "🔔", plain},
		{"a word", "bell", "🔔", plain},
		{"signed", "-5292241917399049891", "🔔", plain},
		{"exponent of a float", "5.29e18", "🔔", plain},
		{"padded", " 5292241917399049891", "🔔", plain},
		{"markup", `1"><b>`, "🔔", plain},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := drawing{id: tt.id, glyph: "🔔"}
			require.Equal(t, tt.wantTag, e.tag())
			require.Equal(t, tt.wantButton, e.on(button))
		})
	}
}

func TestPlainForm(t *testing.T) {
	keyboard := func(rows ...[]models.InlineKeyboardButton) *models.InlineKeyboardMarkup {
		return &models.InlineKeyboardMarkup{InlineKeyboard: rows}
	}
	row := func(buttons ...models.InlineKeyboardButton) []models.InlineKeyboardButton { return buttons }
	send := models.InlineKeyboardButton{Text: "Прислать файл", CallbackData: "d:snd:1", Style: "primary"}
	open := models.InlineKeyboardButton{Text: "Google Диск", URL: "https://example.com"}
	plainSend := models.InlineKeyboardButton{Text: "📤 Прислать файл", CallbackData: "d:snd:1", Style: "primary"}
	typedTag := html.EscapeString(Bell.Tag())

	tests := []struct {
		name      string
		text      string
		kb        *models.InlineKeyboardMarkup
		wantText  string
		wantKB    *models.InlineKeyboardMarkup
		hasCustom bool
	}{
		{name: "nothing to change", text: "<b>Полис</b>", kb: keyboard(row(open)), wantText: "<b>Полис</b>", wantKB: keyboard(row(open))},
		{name: "no keyboard", text: "Полис", wantText: "Полис"},
		{
			name: "every tag of the text", hasCustom: true,
			text:     Shield.Tag() + " <b>Полис</b>\n" + Cal.Tag() + Bell.Tag() + ` <a href="https://example.com">x</a>`,
			wantText: "🛡️ <b>Полис</b>\n📅🔔 <a href=\"https://example.com\">x</a>",
		},
		{
			name: "icons of the buttons", hasCustom: true,
			text: "Полис", kb: keyboard(row(Send.On(send)), row(open, Send.On(send))),
			wantText: "Полис", wantKB: keyboard(row(plainSend), row(open, plainSend)),
		},
		{
			name: "an icon of another pack is dropped", hasCustom: true,
			text: "Полис", kb: keyboard(row(models.InlineKeyboardButton{Text: "Ещё", IconCustomEmojiID: "1"})),
			wantText: "Полис", wantKB: keyboard(row(models.InlineKeyboardButton{Text: "Ещё"})),
		},
		{name: "a title that spells the tag", text: "«" + typedTag + "»", wantText: "«" + typedTag + "»"},
		{name: "a label that spells the tag", kb: keyboard(row(models.InlineKeyboardButton{Text: Bell.Tag()})),
			wantKB: keyboard(row(models.InlineKeyboardButton{Text: Bell.Tag()}))},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var before [][]models.InlineKeyboardButton
			if tt.kb != nil {
				for _, r := range tt.kb.InlineKeyboard {
					before = append(before, append([]models.InlineKeyboardButton(nil), r...))
				}
			}

			text, kb := PlainForm(tt.text, tt.kb)

			require.Equal(t, tt.wantText, text)
			require.Equal(t, tt.wantKB, kb)
			require.Equal(t, tt.hasCustom, hasCustom(tt.text, tt.kb))
			require.False(t, hasCustom(text, kb))
			if tt.kb != nil {
				require.Equal(t, before, tt.kb.InlineKeyboard, "the given keyboard is left as it was")
			}
		})
	}
}
