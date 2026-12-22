package stickerbot_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/admission"
	"github.com/alexe0110/most-app/internal/stickerbot"
	"github.com/alexe0110/most-app/internal/stickerbot/stickerbottest"
)

// batchEnv is an env with a scripted converter.
type batchEnv struct {
	*env
	conv *stickerbottest.FileConverter
	gaps map[int]func() // by the number of the image that comes next
}

func newBatchEnv() batchEnv {
	conv := &stickerbottest.FileConverter{}
	return batchEnv{newEnv(conv), conv, map[int]func(){}}
}

// fails makes the file fail with errs, one per try; after them it is good.
func (e batchEnv) fails(file string, errs ...error) {
	e.conv.On(file, func() error {
		if len(errs) == 0 {
			return nil
		}
		err := errs[0]
		errs = errs[1:]
		return err
	})
}

// before acts right before the file goes to Telegram.
func (e batchEnv) before(file string, act func()) {
	e.conv.On(file, func() error { act(); return nil })
}

// between acts right before image n, when the batch holds no lock.
func (e batchEnv) between(n int, act func()) { e.gaps[n] = act }

func batchOf(n int) stickerbot.Batch {
	b := stickerbot.Batch{Emoji: smile}
	for i := range n {
		b.Files = append(b.Files, fmt.Sprintf("f%d", i+1))
	}
	return b
}

// add runs a batch that nobody stops, without a deadline.
func (e batchEnv) add(ctx context.Context, n int) stickerbot.BatchResult {
	return e.svc.AddBatch(ctx, ctx, alice, batchOf(n), func(i int) {
		if act := e.gaps[i]; act != nil {
			act()
		}
	})
}

// outcomes writes the items as letters: A added, F failed, X failed for good,
// U uncertain, - not started.
func outcomes(r stickerbot.BatchResult) string {
	var sb strings.Builder
	for _, i := range r.Items {
		switch {
		case i.Outcome == stickerbot.BatchAdded:
			sb.WriteByte('A')
		case i.Outcome == stickerbot.BatchUncertain:
			sb.WriteByte('U')
		case i.Outcome == stickerbot.BatchNotStarted:
			sb.WriteByte('-')
		case i.Retry():
			sb.WriteByte('F')
		default:
			sb.WriteByte('X')
		}
	}
	return sb.String()
}

// firstRenders are the numbers of the files rendered, without the repeats.
func firstRenders(files []string) []int {
	var out []int
	for _, f := range slices.Compact(slices.Clone(files)) {
		n, _ := strconv.Atoi(strings.TrimPrefix(f, "f")) // batchOf made the names
		out = append(out, n)
	}
	return out
}

func TestAddBatch(t *testing.T) {
	boom := errors.New("telegram hiccup")
	slow := &stickerbot.RateLimitedError{RetryAfter: 20 * time.Second}
	tests := []struct {
		name     string
		n        int
		setup    func(e batchEnv)
		want     string
		halt     error // errors.Is; nil: every image had its turn
		rendered int   // renders in all, repeated ones included
		took     time.Duration
	}{
		{name: "one", n: 1, want: "A", rendered: 1},
		{name: "ten", n: 10, want: "AAAAAAAAAA", rendered: 10},
		{name: "not an image", n: 4, setup: func(e batchEnv) { e.fails("f2", stickerbot.ErrUnsupportedImage) }, want: "AXAA", rendered: 4},
		{name: "bad files never end it", n: 4, setup: func(e batchEnv) {
			e.fails("f1", stickerbot.ErrImageTooLarge)
			e.fails("f2", stickerbot.ErrFileTooLarge)
			e.fails("f3", stickerbot.ErrUnsupportedImage)
		}, want: "XXXA", rendered: 4},
		{name: "one failure", n: 3, setup: func(e batchEnv) { e.fails("f2", boom) }, want: "AFA", rendered: 3},
		{name: "two failures apart", n: 5, setup: func(e batchEnv) { e.fails("f2", boom); e.fails("f4", boom) }, want: "AFAFA", rendered: 5},
		{name: "two failures in a row", n: 5, setup: func(e batchEnv) { e.fails("f2", boom); e.fails("f3", boom) }, want: "AFF--", halt: stickerbot.ErrBatchBroken, rendered: 3},
		{name: "a dead database", n: 4, setup: func(e batchEnv) {
			e.before("f2", func() { e.repo.Fail("Settings", boom); e.repo.Fail("Ready", boom) })
		}, want: "AF--", halt: stickerbot.ErrBatchBroken, rendered: 2},
		{name: "a set left without a pack", n: 3, setup: func(e batchEnv) {
			e.repo.Fail("CreatePack", boom)
			e.sets.Fail("DeleteSet", boom)
		}, want: "F--", halt: stickerbot.ErrBatchBroken, rendered: 1},
		{name: "an emoji Telegram refuses", n: 4, setup: func(e batchEnv) {
			e.before("f3", func() { e.sets.Fail("Add", stickerbot.ErrBadEmoji) })
		}, want: "AA--", halt: stickerbot.ErrBadEmoji, rendered: 3},
		{name: "an add without a clear answer", n: 5, setup: func(e batchEnv) {
			e.before("f3", func() { e.sets.Fail("Add", boom) })
		}, want: "AAU--", halt: stickerbot.ErrUnconfirmed, rendered: 3},
		{name: "a new pack without a clear answer", n: 3, setup: func(e batchEnv) { e.sets.Fail("Create", boom) }, want: "U--", halt: stickerbot.ErrSetUnconfirmed, rendered: 1},
		{name: "a lost answer that is settled", n: 3, setup: func(e batchEnv) {
			e.before("f2", func() { e.sets.Lose("Add", boom) })
		}, want: "AAA", rendered: 3},
		{name: "Telegram's pause is waited out", n: 3, setup: func(e batchEnv) { e.fails("f2", slow) }, want: "AAA", rendered: 4, took: 20 * time.Second},
		{name: "a second pause for the same image ends it", n: 3, setup: func(e batchEnv) { e.fails("f2", slow, slow) }, want: "A--", halt: slow, rendered: 3, took: 20 * time.Second},
		{name: "a busy bot is waited for", n: 2, setup: func(e batchEnv) { e.fails("f2", admission.ErrBusy, admission.ErrUserBusy) }, want: "AA", rendered: 4, took: 10 * time.Second},
		{name: "but not forever", n: 3, setup: func(e batchEnv) {
			e.conv.On("f2", func() error { return admission.ErrBusy })
		}, want: "A--", halt: admission.ErrBusy, rendered: 5, took: 15 * time.Second},
		{name: "the user's budget is used up", n: 3, setup: func(e batchEnv) { e.fails("f2", admission.ErrRate) }, want: "A--", halt: admission.ErrRate, rendered: 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				e := newBatchEnv()
				if tt.setup != nil {
					tt.setup(e)
				}
				start := time.Now()
				var progress []int
				ctx := t.Context()

				res := e.svc.AddBatch(ctx, ctx, alice, batchOf(tt.n), func(n int) { progress = append(progress, n) })

				require.Equal(t, tt.want, outcomes(res))
				if tt.halt == nil {
					require.NoError(t, res.Halt)
				} else {
					require.ErrorIs(t, res.Halt, tt.halt)
				}
				require.Len(t, e.conv.Rendered(), tt.rendered)
				require.Equal(t, tt.took, time.Since(start))
				require.Equal(t, firstRenders(e.conv.Rendered()), progress, "each image is announced once, before it")
				total := 0
				for _, p := range res.Packs {
					total += p.Added
				}
				require.Equal(t, strings.Count(tt.want, "A"), total)
			})
		})
	}
}
