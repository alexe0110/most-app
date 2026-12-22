package stickerbot

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// Telegram may answer without unique ids: then no sticker is named, so no undo
// can remove a wrong one.
func TestAddedStickerWithoutUniqueIDs(t *testing.T) {
	set := func(ids ...string) Set {
		var s Set
		for i, id := range ids {
			s.Stickers = append(s.Stickers, SetSticker{FileID: string(rune('a' + i)), UniqueID: id})
		}
		return s
	}
	tests := []struct {
		name          string
		before, after Set
		want          string // unique id of the named sticker
	}{
		{"the new one has none", set("x"), set("x", ""), ""},
		{"none has one", set(""), set("", ""), ""},
		{"only the older ones have none", set(""), set("", "y"), "y"},
		{"moved to the front in @Stickers", set("x", "z"), set("y", "z", "x"), "y"},
		{"beside two copies of another", set("x", "x"), set("x", "y", "x"), "y"},
		{"another copy of one there twice", set("x", "x"), set("x", "x", "x"), ""},
		{"new set read empty", set(), set(), ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, addedSticker(&tt.before, tt.after).UniqueID)
		})
	}
}
