package telegram

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/fileop"
	"github.com/alexe0110/most-app/internal/platform/tg"
)

func TestDialogs_limits(t *testing.T) {
	const half = fileop.MaxPhotosBytes / 2
	many := make([]image, fileop.MaxPhotos-1)
	for i := range many {
		many[i] = image{msgID: 1000 + i}
	}
	tests := []struct {
		name       string
		have, more []image
		want       added // without the draft
		pages      int
	}{
		{"the last page", many, []image{{msgID: 1}}, added{taken: 1}, fileop.MaxPhotos},
		{"one page too many", many, []image{{msgID: 1}, {msgID: 2}}, added{taken: 1, extra: 1}, fileop.MaxPhotos},
		{"exactly the size", []image{{msgID: 1, size: half}}, []image{{msgID: 2, size: half}}, added{taken: 1}, 2},
		{"too large together, the next one fits", []image{{msgID: 1, size: half}},
			[]image{{msgID: 2, size: half + 1}, {msgID: 3, size: half}}, added{taken: 1, tooMuch: 1}, 2},
		{"an unknown size", []image{{msgID: 1, size: 2 * half}}, []image{{msgID: 2}}, added{taken: 1}, 2},
		{"the same message", []image{{msgID: 1}}, []image{{msgID: 1}}, added{}, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newDialogs()
			s.add(1, 1, tt.have, true)
			before, _ := s.drafts.Get(1)

			got := s.add(1, 1, tt.more, true)

			after, _ := s.drafts.Get(1)
			require.Equal(t, got.taken == 0, before.token == after.token, "the buttons change with the images")
			require.Len(t, after.images, tt.pages)
			require.IsIncreasing(t, append([]int{0}, ids(after)...))
			got.draft = draft{}
			require.Equal(t, tt.want, got)
			s.cancel(1) // stops the timer
		})
	}
}

func ids(d draft) []int {
	out := make([]int, len(d.images))
	for i, img := range d.images {
		out[i] = img.msgID
	}
	return out
}

// File ids do not outlive the term /privacy names, even if nobody writes to the
// bot any more, and there is room for a bounded number of users.
func TestDialogs_forgets(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newDialogs()
		require.Equal(t, tg.MaxStoreEntries, s.drafts.Limit())
		s.add(1, 1, []image{{msgID: 1}}, true)
		time.Sleep(draftTTL / 2)
		s.add(1, 1, []image{{msgID: 2}}, true)
		s.add(2, 2, []image{{msgID: 1}}, true)
		s.cancel(2)
		require.Equal(t, 1, s.drafts.Len())

		time.Sleep(draftTTL - time.Second)
		synctest.Wait()
		require.Equal(t, 1, s.drafts.Len(), "the term counts from the last action")

		time.Sleep(2 * time.Second)
		synctest.Wait()
		require.Zero(t, s.drafts.Len())
	})
}
