package telegram

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/convert"
	"github.com/alexe0110/most-app/internal/platform/tg"
	"github.com/alexe0110/most-app/internal/stickerbot"
)

// The question about the text promises what the font has, and names what it lacks.
func TestAskText_isTrueOfTheFont(t *testing.T) {
	missing, err := convert.MissingGlyphs(textAskText)
	require.NoError(t, err)
	require.Equal(t, "ӘҒҚҢӨҰҮҺ", string(missing))
	const russian, punctuation = "абвгдеёжзийклмнопрстуфхцчшщъыьэюя", ` .,!?:;-–—…«»„“”"'()[]/\&@#№%+=*_~`
	letters := russian + "abcdefghijklmnopqrstuvwxyz"
	missing, err = convert.MissingGlyphs(letters + strings.ToUpper(letters) + "0123456789" + punctuation)
	require.NoError(t, err)
	require.Empty(t, string(missing))
}

func TestMissingText(t *testing.T) {
	list := func(s string) string { return strings.Join(strings.Split(s, ""), ", ") }
	many := "абвгдежзик" // any characters will do
	tests := []struct{ name, missing, want string }{
		{"one", "🔥", fmt.Sprintf(textTextMissing, "🔥")},
		{"several", "әқ", fmt.Sprintf(textTextMissing, "ә, қ")},
		{"as many as fit", many, fmt.Sprintf(textTextMissing, list(many))},
		{"more", many + "лм", fmt.Sprintf(textTextMissingMore, list(many), 2)},
		{"invisible ones are left out", "❤\ufe0f\u200d🔥", fmt.Sprintf(textTextMissing, "❤, 🔥")},
		{"only invisible ones", "\ufe0f\u200d\u0301\u0007", textTextHidden},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, missingText([]rune(tt.missing)))
		})
	}
}

// The next text is the title the bot asked for, so it cannot ask for another one.
func TestStyle_titleFirst(t *testing.T) {
	m := newMemoryEnv(t)
	ctx := tg.ContextWithUserID(t.Context(), "user-1")
	tok, d := m.waiting()
	d.stage = stageStyle
	m.h.st.prompted(tok, d)
	m.h.st.askTitle(lockUser, titleWait{prompt: "?"})

	m.h.callback(ctx, m.b, pressed(styleData(tok, styleAsk)))

	got, ok := m.h.st.peek(tok, lockUser)
	require.True(t, ok)
	require.Equal(t, d, got, "nothing changes")
	require.Equal(t, []string{"answerCallbackQuery"}, m.api.methods())
	_, waits := m.h.st.titles.Get(lockUser)
	require.True(t, waits)

	m.h.st.titles.Delete(lockUser)
	m.h.callback(ctx, m.b, pressed(styleData(tok, styleAsk)))
	got, _ = m.h.st.peek(tok, lockUser)
	require.Equal(t, stageText, got.stage)
}

// A title asked for while the bot waits for the text of a sticker gets the next
// text; the one after it is for the sticker.
func TestStyle_typedTitleWins(t *testing.T) {
	m := newMemoryEnv(t)
	ctx := tg.ContextWithUserID(t.Context(), "user-1")
	tok, d := m.waiting()
	d.stage = stageText
	m.h.st.prompted(tok, d)
	m.h.st.askTitle(lockUser, titleWait{prompt: "?"})

	m.h.onText(ctx, m.b, typed("Коты"))
	got, _ := m.h.st.peek(tok, lockUser)
	require.Empty(t, got.style.Text)
	require.Equal(t, stageText, got.stage)

	m.h.onText(ctx, m.b, typed("Мяу"))
	got, _ = m.h.st.peek(tok, lockUser)
	require.Equal(t, stickerbot.Style{Text: "Мяу"}, got.style)
	require.Equal(t, stagePreview, got.stage)
}

// Every screen that can be under the photo of a sticker fits a caption: 1024
// characters, in UTF-16 units.
func TestStyleCaptions_fit(t *testing.T) {
	family := "👨\u200d👩\u200d👧\u200d👦"
	d := draft{
		photo: stickerPhoto, transparent: true, style: stickerbot.Style{Outline: stickerbot.OutlineThin},
		emoji: strings.TrimSpace(strings.Repeat(family+" ", stickerbot.MaxEmoji)),
	}
	_, err := stickerbot.ParseEmoji(d.emoji)
	require.NoError(t, err)
	require.Contains(t, previewCaption(d), textPreviewTinted)
	require.Contains(t, styleCaption(d), textStyleNoEdge)
	for _, text := range []string{previewCaption(d), styleCaption(d), fmt.Sprintf(textAskText, textLimit()), textTextNoRoom} {
		require.LessOrEqual(t, len(utf16.Encode([]rune(text))), 1024, text)
	}
}
