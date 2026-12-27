package converter_test

import (
	"maps"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/docsbottest"
	"github.com/alexe0110/most-app/internal/docsbot/telegram/converter"
	"github.com/alexe0110/most-app/internal/platform/tg"
)

// The tokens of the buttons are gone after a restart. The button says that it no
// longer works, and the photos that wait for a category still wait.
func TestRestart_buttonsWithoutToken(t *testing.T) {
	t.Parallel()
	tests := []struct {
		data    string
		want    string
		cleared bool // the message loses its buttons
	}{
		{"conv:alb:aa00000000000000", converter.TextAlbumOld, false}, // «Сохранить по отдельности» next to it still works
		{"conv:sv:aa00000000000000", converter.TextResultOld, true},
		{"conv:skip:aa00000000000000", converter.TextResultOld, true},
		{"conv:sv:", converter.TextResultOld, true},
		{"conv:sv", converter.TextResultOld, true},
	}
	for _, tt := range tests {
		t.Run(tt.data, func(t *testing.T) {
			t.Parallel()
			h := newConvHarness(t)
			ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
			for _, uid := range []string{"p1", "p2"} {
				h.repo.Seed(docsbot.Document{
					UserID: docsbottest.TestUserID, Status: docsbot.StatusPending,
					MediaGroupID: "alb", TgFileUniqueID: uid,
				})
			}
			originals := maps.Clone(h.repo.Docs)

			for range 3 {
				h.bot.ProcessUpdate(ctx, callbackOn(tt.data, 5))
			}

			require.Equal(t, tt.want, h.lastText())
			require.Equal(t, tt.cleared, h.edits > 0)
			require.Empty(t, h.docs)
			require.Empty(t, h.downloads)
			require.Empty(t, h.repo.Events)
			require.Equal(t, originals, h.repo.Docs)
		})
	}
}
