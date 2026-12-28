package telegram

import (
	"fmt"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
)

func TestToastFor(t *testing.T) {
	data := func(s string) callbackData {
		c, _ := parseCallback(s)
		return c
	}
	require.Equal(t, toastSending, toastFor(data("d:snd:1")))
	require.Equal(t, toastDone, toastFor(data("d:sc:1:other")))
	require.Empty(t, toastFor(data("d:rn:1")))
	require.Empty(t, toastFor(data("d:")))
	require.Empty(t, toastFor(callbackData{}))
}

func TestAlbumText_plurals(t *testing.T) {
	tests := []struct {
		n             int
		photos, files string
	}{
		{1, "🖼️ <b>Полис</b>\nФото", "📄 <b>Полис</b>"},
		{2, "🖼️ <b>2 фотографии</b>", "📄 <b>2 файла</b>"},
		{5, "🖼️ <b>5 фотографий</b>", "📄 <b>5 файлов</b>"},
		{11, "🖼️ <b>11 фотографий</b>", "📄 <b>11 файлов</b>"},
		{21, "🖼️ <b>21 фотография</b>", "📄 <b>21 файл</b>"},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprint(tt.n), func(t *testing.T) {
			files := slices.Repeat([]docsbot.Document{{Title: "Полис", Kind: docsbot.KindDocument}}, tt.n)
			require.Equal(t, tt.files+"\n\n"+askNew("?"), glyphs(albumText(albumState{}, files, "?")))
			photos := slices.Repeat([]docsbot.Document{{Title: "Полис", Kind: docsbot.KindPhoto}}, tt.n)
			require.Equal(t, tt.photos+"\n\n"+askNew("?"), glyphs(albumText(albumState{}, photos, "?")))
		})
	}
}
