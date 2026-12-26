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
	pdfs := make([]source, maxDraftFiles)
	for i := range pdfs {
		pdfs[i] = source{msgID: 1000 + i, kind: kindPDF}
	}
	many := make([]source, fileop.MaxPhotos-1)
	for i := range many {
		many[i] = source{msgID: 1000 + i}
	}
	tests := []struct {
		name       string
		have, more []source
		want       added // without the draft
		pages      int
	}{
		{"the last page", many, []source{{msgID: 1}}, added{taken: 1}, fileop.MaxPhotos},
		{"one page too many", many, []source{{msgID: 1}, {msgID: 2}}, added{taken: 1, extra: 1}, fileop.MaxPhotos},
		{"exactly the size", []source{{msgID: 1, size: half}}, []source{{msgID: 2, size: half}}, added{taken: 1}, 2},
		{"too large together, the next one fits", []source{{msgID: 1, size: half}},
			[]source{{msgID: 2, size: half + 1}, {msgID: 3, size: half}}, added{taken: 1, tooMuch: 1}, 2},
		{"an unknown size", []source{{msgID: 1, size: 2 * half}}, []source{{msgID: 2}}, added{taken: 1}, 2},
		{"the same message", []source{{msgID: 1}}, []source{{msgID: 1}}, added{}, 1},
		{"one PDF too many", pdfs, []source{{msgID: 1, kind: kindPDF}}, added{extra: 1}, maxDraftFiles},
		{"PDFs too large together", []source{{msgID: 1, size: half, kind: kindPDF}}, []source{{msgID: 2, size: half + 1, kind: kindPDF}}, added{tooMuch: 1}, 1},
		{"another kind starts a draft", many, []source{{msgID: 1, kind: kindPDF}}, added{taken: 1}, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newDialogs()
			s.add(1, 1, batch{files: tt.have, together: true})
			before, _ := s.drafts.Get(1)

			got := s.add(1, 1, batch{files: tt.more, together: true})

			after, _ := s.drafts.Get(1)
			require.Equal(t, got.taken == 0, before.token == after.token, "the buttons change with the files")
			require.Len(t, after.files, tt.pages)
			require.IsIncreasing(t, append([]int{0}, ids(after)...))
			got.draft = draft{}
			require.Equal(t, tt.want, got)
			s.cancel(1) // stops the timer
		})
	}
}

func ids(d draft) []int {
	out := make([]int, len(d.files))
	for i, f := range d.files {
		out[i] = f.msgID
	}
	return out
}

// File ids do not outlive the term /privacy names, even if nobody writes to the
// bot any more, and there is room for a bounded number of users.
func TestDialogs_forgets(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newDialogs()
		require.Equal(t, tg.MaxStoreEntries, s.drafts.Limit())
		s.add(1, 1, batch{files: []source{{msgID: 1}}, together: true})
		time.Sleep(draftTTL / 2)
		s.add(1, 1, batch{files: []source{{msgID: 2}}, together: true})
		s.add(2, 2, batch{files: []source{{msgID: 1}}, together: true})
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

// The same about the bot a user came from.
func TestArrivals_forgets(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := newArrivals()
		require.Equal(t, tg.MaxStoreEntries, a.users.Limit())
		a.mark(1, "files")
		time.Sleep(arrivalTTL / 2)
		a.mark(1, "files")
		a.mark(2, "files")
		require.Equal(t, "files", a.take(2))
		require.Empty(t, a.take(2))

		time.Sleep(arrivalTTL - time.Second)
		synctest.Wait()
		require.Equal(t, 1, a.users.Len(), "the term counts from the last start")

		time.Sleep(2 * time.Second)
		synctest.Wait()
		require.Zero(t, a.users.Len())
	})
}
