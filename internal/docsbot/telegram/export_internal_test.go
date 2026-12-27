package telegram

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-telegram/bot"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
)

func TestExportGap_scalesWithAlbumSize(t *testing.T) {
	d := &docs{pauseFile: 50 * time.Millisecond, pauseAlbum: time.Second}
	require.Equal(t, 50*time.Millisecond, d.exportGap(1))
	require.Equal(t, 2*time.Second, d.exportGap(2))
	require.Equal(t, 10*time.Second, d.exportGap(10))
}

func TestExportGuard(t *testing.T) {
	tests := []struct{ first, second dataTask }{
		{taskExport, taskExport},
		{taskExport, taskDeletion},
		{taskDeletion, taskExport},
		{taskDeletion, taskDeletion},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprint(tt.first, " then ", tt.second), func(t *testing.T) {
			d := &docs{exports: map[docsbot.UserID]dataTask{}}
			require.Equal(t, taskNone, d.startTask("a", tt.first))
			require.Equal(t, tt.first, d.startTask("a", tt.second), "one at a time per user")
			require.Equal(t, taskNone, d.startTask("b", tt.second), "other users are independent")
			d.finishTask("a")
			require.Equal(t, taskNone, d.startTask("a", tt.second), "released after finish")
		})
	}
}

// Of an export and a deletion started at once exactly one runs.
func TestExportGuard_race(t *testing.T) {
	d := &docs{exports: map[docsbot.UserID]dataTask{}}
	for range 100 {
		var started atomic.Int32
		var done sync.WaitGroup
		for _, task := range []dataTask{taskExport, taskDeletion} {
			done.Go(func() {
				if d.startTask("a", task) == taskNone {
					started.Add(1)
				}
			})
		}
		done.Wait()
		require.EqualValues(t, 1, started.Load())
		d.finishTask("a")
	}
}

// Should the documents ever go while an export runs, it publishes nothing of them.
func TestInvalidateExport(t *testing.T) {
	d := newDocs(nil, nil, slog.New(slog.DiscardHandler))
	require.Equal(t, taskNone, d.startTask("a", taskExport))
	require.True(t, d.saveExportProgress("a", exportProgress{sent: 1}))

	d.invalidateExport("a")

	_, found := d.exportProgress.Get("a")
	require.False(t, found)
	require.False(t, d.saveExportProgress("a", exportProgress{sent: 2}))
	require.NotEqual(t, taskNone, d.startTask("a", taskExport), "it still holds the claim")
	d.finishTask("a")
	require.Equal(t, taskNone, d.startTask("a", taskExport))
	require.True(t, d.saveExportProgress("a", exportProgress{sent: 1}))
}

func TestRetryOnRateLimit(t *testing.T) {
	d := &docs{log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	limited := &bot.TooManyRequestsError{Message: "slow down", RetryAfter: 0}
	boom := io.ErrUnexpectedEOF
	tests := []struct {
		name      string
		results   []error
		wantCalls int
		wantErr   error
	}{
		{"ok", []error{nil}, 1, nil},
		{"other error is not retried", []error{boom}, 1, boom},
		{"429 then ok", []error{limited, nil}, 2, nil},
		{"429 twice gives up", []error{limited, limited}, 2, limited},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			calls := 0
			budget := maxRetryAfter
			err := d.retryOnRateLimit(t.Context(), &budget, func() error {
				calls++
				return tt.results[calls-1]
			})
			require.Equal(t, tt.wantCalls, calls)
			require.Equal(t, tt.wantErr, err)
		})
	}
}

func TestExportBatches(t *testing.T) {
	photo := func(n int) []docsbot.Document { return repeatDocs(docsbot.KindPhoto, n) }
	file := func(n int) []docsbot.Document { return repeatDocs(docsbot.KindDocument, n) }
	cat := func(parts ...[]docsbot.Document) []docsbot.Document {
		var out []docsbot.Document
		for _, p := range parts {
			out = append(out, p...)
		}
		return out
	}
	tests := []struct {
		name string
		in   []docsbot.Document
		want []int // batch sizes
	}{
		{"nothing", nil, nil},
		{"one", photo(1), []int{1}},
		{"ten fit one album", photo(10), []int{10}},
		{"eleven split", photo(11), []int{10, 1}},
		{"twenty five", file(25), []int{10, 10, 5}},
		{"kinds are never mixed", cat(photo(3), file(2), photo(1)), []int{3, 2, 1}},
		{"alternating", cat(photo(1), file(1), photo(1), file(1)), []int{1, 1, 1, 1}},
		{"run continues after a switch", cat(file(1), photo(12)), []int{1, 10, 2}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got []int
			total := 0
			for _, batch := range exportBatches(tt.in) {
				got = append(got, len(batch))
				total += len(batch)
				for _, d := range batch {
					require.Equal(t, batch[0].Kind == docsbot.KindPhoto, d.Kind == docsbot.KindPhoto)
				}
			}
			require.Equal(t, tt.want, got)
			require.Equal(t, len(tt.in), total, "nothing lost")
		})
	}
}

func repeatDocs(kind docsbot.Kind, n int) []docsbot.Document {
	out := make([]docsbot.Document, n)
	for i := range out {
		out[i] = docsbot.Document{Kind: kind}
	}
	return out
}

func TestRetryOnRateLimit_respectsBudgetAndDeadline(t *testing.T) {
	d := &docs{log: slog.New(slog.DiscardHandler)}
	limited := &bot.TooManyRequestsError{RetryAfter: 1}
	for _, tt := range []struct {
		name            string
		budget, timeout time.Duration
	}{
		{"remaining wait budget", 100 * time.Millisecond, time.Minute},
		{"remaining context deadline", time.Minute, 100 * time.Millisecond},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), tt.timeout)
			defer cancel()
			calls := 0
			budget := tt.budget
			err := d.retryOnRateLimit(ctx, &budget, func() error { calls++; return limited })
			require.ErrorIs(t, err, limited)
			require.Equal(t, 1, calls)
			require.Equal(t, tt.budget, budget, "must not truncate the requested wait")
		})
	}
}
