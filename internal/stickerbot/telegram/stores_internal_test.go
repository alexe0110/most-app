package telegram

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/stickerbot"
)

// A rename whose save failed is offered again only if the user has not moved on.
func TestCanRestoreRename(t *testing.T) {
	const user = 7
	want := stickerbot.RenamePreview{Rename: stickerbot.Rename{Pack: "p", Title: "Псы"}}
	tests := []struct {
		name      string
		meanwhile func(*stores)
		restore   bool
	}{
		{"nothing happened", func(*stores) {}, true},
		{"another preview", func(s *stores) { s.putRename(user, want, firstPage()) }, false},
		{"another user's preview", func(s *stores) { s.putRename(user+1, want, firstPage()) }, true},
		{"data deleted", func(s *stores) { s.forget(user) }, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newStores(time.Now)
			tok := s.putRename(user, want, firstPage())
			_, ok := s.takeRename(tok, user+1)
			require.False(t, ok, "another user's tap")
			d, ok := s.takeRename(tok, user)
			require.True(t, ok)
			require.Equal(t, want.Rename, d.want)
			_, ok = s.takeRename(tok, user)
			require.False(t, ok, "taken once")
			tt.meanwhile(s)
			require.Equal(t, tt.restore, s.canRestoreRename(tok, user))
		})
	}
}
