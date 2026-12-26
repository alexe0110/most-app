package admission

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestBudgetUserBurstAndCleanup(t *testing.T) {
	now := time.Unix(0, 0)
	b := New(1, nil, func() time.Time { return now })
	for range burst / Batch {
		_, release, err := b.Acquire(t.Context(), "a", Batch)
		require.NoError(t, err)
		release()
	}
	_, _, err := b.Acquire(t.Context(), "a", Single)
	require.ErrorIs(t, err, ErrRate)
	_, release, err := b.Acquire(t.Context(), "b", Single)
	require.NoError(t, err)
	release()
	now = now.Add(refill)
	_, release, err = b.Acquire(t.Context(), "a", Single)
	require.NoError(t, err)
	release()
	now = now.Add(userTTL)
	_, release, err = b.Acquire(t.Context(), "c", Single)
	require.NoError(t, err)
	release()
	require.Len(t, b.users, 1)
}

func TestBudgetRateRetryAfter(t *testing.T) {
	tests := []struct {
		name    string
		spent   []int
		elapsed time.Duration // since the last operation, less than a refill
		cost    int
		want    time.Duration // 0: admitted
	}{
		{"empty, one file", slices.Repeat([]int{Batch}, burst/Batch), 0, Single, refill},
		{"empty, a batch", slices.Repeat([]int{Batch}, burst/Batch), 0, Batch, 3 * refill},
		{"a part of the wait has passed", slices.Repeat([]int{Batch}, burst/Batch), 2 * time.Second, Batch, 3*refill - 2*time.Second},
		{"a refill has passed", slices.Repeat([]int{Batch}, burst/Batch), refill + time.Second, Batch, 2*refill - time.Second},
		{"some credit left", slices.Repeat([]int{Single}, burst-1), time.Second, Batch, 2*refill - time.Second},
		{"enough credit", slices.Repeat([]int{Single}, burst-Batch), 0, Batch, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			now := time.Unix(0, 0)
			b := New(1, nil, func() time.Time { return now })
			for _, cost := range tt.spent {
				_, release, err := b.Acquire(t.Context(), "a", cost)
				require.NoError(t, err)
				release()
			}
			now = now.Add(tt.elapsed)

			_, _, err := b.Acquire(t.Context(), "a", tt.cost)

			if tt.want == 0 {
				require.NoError(t, err)
				return
			}
			require.ErrorIs(t, err, ErrRate)
			require.True(t, Rejected(err))
			var rate *RateError
			require.ErrorAs(t, err, &rate)
			require.Equal(t, tt.want, rate.RetryAfter)

			now = now.Add(rate.RetryAfter - 1)
			_, _, err = b.Acquire(t.Context(), "a", tt.cost)
			require.ErrorIs(t, err, ErrRate, "not a moment too early")
			now = now.Add(1)
			_, _, err = b.Acquire(t.Context(), "a", tt.cost)
			require.NoError(t, err, "nor too late")
		})
	}
}

func TestBudgetUserCardinality(t *testing.T) {
	now := time.Unix(0, 0)
	b := New(1, nil, func() time.Time { return now })
	for i := range userCap {
		_, release, err := b.Acquire(t.Context(), fmt.Sprint(i), Single)
		require.NoError(t, err)
		release()
	}
	_, _, err := b.Acquire(t.Context(), "extra", Single)
	require.ErrorIs(t, err, ErrBusy)
	now = now.Add(userTTL)
	_, release, err := b.Acquire(t.Context(), "extra", Single)
	require.NoError(t, err)
	release()
	require.Len(t, b.users, 1)
}

func TestBudgetRetainsActualWork(t *testing.T) {
	b := New(1, nil, nil)
	ctx, release, err := b.Acquire(t.Context(), "a", Single)
	require.NoError(t, err)
	workerRelease, err := Worker(ctx)
	require.NoError(t, err)
	_, err = Worker(ctx)
	require.ErrorIs(t, err, ErrBusy)
	release()
	release()
	_, _, err = b.Acquire(t.Context(), "a", Single)
	require.ErrorIs(t, err, ErrUserBusy)
	waitCtx, cancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
	defer cancel()
	_, _, err = b.Acquire(waitCtx, "b", Single)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	workerRelease()
	workerRelease()
	_, release, err = b.Acquire(t.Context(), "b", Single)
	require.NoError(t, err)
	release()
}

func TestBudgetBoundedQueue(t *testing.T) {
	b := New(1, nil, nil)
	_, release, err := b.Acquire(t.Context(), "a", Single)
	require.NoError(t, err)
	defer release()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	results := make(chan error, queueSize)
	for i := range queueSize {
		go func() {
			_, done, err := b.Acquire(ctx, fmt.Sprint(i), Single)
			if done != nil {
				done()
			}
			results <- err
		}()
	}
	require.Eventually(t, func() bool { return len(b.queue) == queueSize }, time.Second, time.Millisecond)
	_, _, err = b.Acquire(ctx, "overflow", Single)
	require.ErrorIs(t, err, ErrBusy)
	_, _, err = b.Acquire(ctx, "0", Single)
	require.ErrorIs(t, err, ErrUserBusy)
	cancel()
	for range queueSize {
		require.ErrorIs(t, <-results, context.Canceled)
	}
	require.Empty(t, b.queue)
}

func TestReservationKeepsUserBusyWithoutTakingSlot(t *testing.T) {
	b := New(1, nil, nil)
	r, err := b.Reserve(t.Context(), "a", Single)
	require.NoError(t, err)
	defer r.Cancel()
	_, _, err = b.Acquire(t.Context(), "a", Single)
	require.ErrorIs(t, err, ErrUserBusy)
	_, release, err := b.Acquire(t.Context(), "b", Single)
	require.NoError(t, err)
	release()
	ctx, done, err := r.Acquire(t.Context())
	require.NoError(t, err)
	r.Cancel() // cannot free the slot transferred to the lease
	workerDone, err := Worker(ctx)
	require.NoError(t, err)
	done()
	_, _, err = b.Acquire(t.Context(), "a", Single)
	require.ErrorIs(t, err, ErrUserBusy)
	workerDone()
	_, release, err = b.Acquire(t.Context(), "a", Single)
	require.NoError(t, err)
	release()
}

func TestReservationCancelReleasesUser(t *testing.T) {
	b := New(1, nil, nil)
	r, err := b.Reserve(t.Context(), "a", Single)
	require.NoError(t, err)
	r.Cancel()
	r.Cancel()
	_, _, err = r.Acquire(t.Context())
	require.ErrorIs(t, err, ErrUserBusy)
	_, release, err := b.Acquire(t.Context(), "a", Single)
	require.NoError(t, err)
	release()
}
