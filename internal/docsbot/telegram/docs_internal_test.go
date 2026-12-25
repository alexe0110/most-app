package telegram

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/telegram/converter"
)

func TestToastFor(t *testing.T) {
	data := func(s string) callbackData {
		c, _ := parseCallback(s)
		return c
	}
	require.Equal(t, toastSending, toastFor(data("d:snd:1")))
	require.Equal(t, toastDone, toastFor(data("d:sc:1:other")))
	require.Equal(t, toastDone, toastFor(data("d:dy:1")))
	require.Empty(t, toastFor(data("d:rn:1")))
	require.Empty(t, toastFor(data("d:")))
	require.Empty(t, toastFor(callbackData{}))
}

func TestAlbumText_plurals(t *testing.T) {
	pick := docsbot.Document{ID: "d", Title: "Полис", Kind: docsbot.KindDocument}
	tests := []struct {
		n             int
		photos, files string
	}{
		{1, "📄 <b>Полис</b>", "📄 <b>Полис</b>"},
		{2, "🖼️ <b>2 фотографии</b>", "📄 <b>2 файла</b>"},
		{5, "🖼️ <b>5 фотографий</b>", "📄 <b>5 файлов</b>"},
		{11, "🖼️ <b>11 фотографий</b>", "📄 <b>11 файлов</b>"},
		{21, "🖼️ <b>21 фотография</b>", "📄 <b>21 файл</b>"},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprint(tt.n), func(t *testing.T) {
			st := albumState{pick: pick, fresh: make([]docsbot.DocumentID, tt.n)}
			require.Equal(t, tt.files+"\n\n?", glyphs(albumText(st, "?")))
			st.images = make([]converter.AlbumImage, tt.n)
			require.Equal(t, tt.photos+"\n\n?", glyphs(albumText(st, "?")))
		})
	}
}
