package stickerbot_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/stickerbot"
	"github.com/alexe0110/most-app/internal/stickerbot/stickerbottest"
)

func TestStickerText(t *testing.T) {
	t.Parallel()
	longest := strings.Repeat("щ", stickerbot.MaxStickerText)
	tests := []struct {
		name, typed string
		want        string
		missing     string // the characters the font lacks
		err         error
	}{
		{name: "as typed", typed: "Ну всё, я пошёл!", want: "Ну всё, я пошёл!"},
		{name: "empty"},
		{name: "nothing but spaces", typed: " \n\t\u00a0 "},
		{name: "spaces and lines collapse", typed: "  Ну \n\n всё,\tя\u00a0пошёл ", want: "Ну всё, я пошёл"},
		{name: "й and ё of two characters", typed: "и\u0306е\u0308 И\u0306Е\u0308", want: "йё ЙЁ"},
		{name: "the longest", typed: longest, want: longest},
		{name: "one more", typed: longest + "щ", err: stickerbot.ErrTextTooLong},
		{name: "the spaces around do not count", typed: "  " + longest + "\n", want: longest},
		{name: "neither do the marks of й", typed: strings.Repeat("и\u0306", stickerbot.MaxStickerText), want: strings.Repeat("й", stickerbot.MaxStickerText)},
		{name: "kazakh", typed: "Сәлем, қалың қалай?", missing: "әқң"},
		{name: "emoji", typed: "🔥❤️", missing: "🔥❤\ufe0f"},
		{name: "mixed", typed: "Огонь 🔥 и ₸ 🔥", missing: "🔥₸"},
		{name: "a mark of another letter", typed: "за\u0301мок", missing: "\u0301"},
		{name: "too long comes first", typed: longest + "🔥", err: stickerbot.ErrTextTooLong},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := defaultEnv().svc.StickerText(tt.typed)
			require.Equal(t, tt.want, got)
			if tt.missing != "" {
				var missing *stickerbot.MissingGlyphsError
				require.ErrorAs(t, err, &missing)
				require.Equal(t, tt.missing, string(missing.Runes))
				for _, r := range missing.Runes {
					require.NotContains(t, err.Error(), string(r), "errors get logged")
				}
				return
			}
			require.ErrorIs(t, err, tt.err)
		})
	}
}

func TestStyle_WithText(t *testing.T) {
	t.Parallel()
	plate := stickerbot.Style{Outline: stickerbot.OutlineThin, Text: "Мяу", Lettering: stickerbot.LetteringPlate}
	require.Equal(t, stickerbot.Style{Outline: stickerbot.OutlineThin, Text: "Гав", Lettering: stickerbot.LetteringPlate}, plate.WithText("Гав"))
	require.Equal(t, stickerbot.Style{Outline: stickerbot.OutlineThin}, plate.WithText(""), "nothing is left of the text")
}

func TestStyle_Tinted(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		style stickerbot.Style
		want  bool
	}{
		{"as it is", stickerbot.Style{}, false},
		{"outline", stickerbot.Style{Outline: stickerbot.OutlineThin}, true},
		{"text with a contour", stickerbot.Style{Text: "Мяу"}, false},
		{"text on a plate", stickerbot.Style{Text: "Мяу", Lettering: stickerbot.LetteringPlate}, true},
		{"a plate without a text is not drawn", stickerbot.Style{Lettering: stickerbot.LetteringPlate}, false},
		{"outline and a text with a contour", stickerbot.Style{Outline: stickerbot.OutlineThick, Text: "Мяу"}, true},
	}
	for _, tt := range tests {
		require.Equal(t, tt.want, tt.style.Tinted(), tt.name)
	}
}

// uploaded keeps the pictures given to Telegram.
type uploaded struct {
	stickerbot.Sets
	png []string
}

func (u *uploaded) Upload(ctx context.Context, user int64, png []byte) (string, error) {
	u.png = append(u.png, string(png))
	return u.Sets.Upload(ctx, user, png)
}

// The pack gets the look it was asked for; an album has none.
func TestAddSticker_style(t *testing.T) {
	t.Parallel()
	e := defaultEnv()
	sets := &uploaded{Sets: e.sets}
	svc := stickerbot.NewService(stickerbot.Ports{
		Repo: e.repo, Files: stickerbottest.FakeFiles{}, Converter: stickerbottest.FakeConverter{}, Sets: sets, Payments: e.pay,
	}, bot, stickerbot.Titles{Stickers: "Мои стикеры", Mosaic: "Мозаика"})
	look := stickerbot.Style{Outline: stickerbot.OutlineThin, Text: "Мяу", Lettering: stickerbot.LetteringPlate}

	_, err := svc.AddSticker(t.Context(), alice, stickerbot.Picture{FileID: "a", Style: look}, smile)
	require.NoError(t, err)
	_, err = svc.AddSticker(t.Context(), alice, pic("b"), smile)
	require.NoError(t, err)
	res := svc.AddBatch(t.Context(), t.Context(), alice, stickerbot.Batch{Files: []string{"c"}, Emoji: smile}, func(int) {})
	require.Equal(t, 1, res.Count(stickerbot.BatchAdded))

	require.Equal(t, []string{"png:a+thin+«Мяу»+plate", "png:b", "png:c"}, sets.png)
}
