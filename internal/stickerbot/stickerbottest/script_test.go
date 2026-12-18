package stickerbottest_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/stickerbot"
	"github.com/alexe0110/most-app/internal/stickerbot/stickerbottest"
)

// hangGuard only fails a test that would otherwise hang; nothing waits for it
// to pass.
const hangGuard = 5 * time.Second

const setName = "pack_by_bot"

var errBoom = errors.New("boom")

type fakes struct {
	repo *stickerbottest.FakeRepo
	sets *stickerbottest.FakeSets
	pay  *stickerbottest.FakePayments
}

func newFakes() *fakes {
	return &fakes{
		repo: stickerbottest.NewFakeRepo(time.Now),
		sets: stickerbottest.NewFakeSets(),
		pay:  &stickerbottest.FakePayments{},
	}
}

func newSet() stickerbot.NewSet {
	return stickerbot.NewSet{
		User: 1, Kind: stickerbot.KindStickers, Name: setName, Title: "Pack",
		Stickers: []stickerbot.InputSticker{{PNG: []byte("png"), Emoji: []string{"🙂"}}},
	}
}

// op is one scripted fake call and how to see that it took effect.
type op struct {
	method string
	script func(*fakes) *stickerbottest.Script
	call   func(context.Context, *fakes) error
	done   func(*fakes) bool
}

func createSet() op {
	return op{
		method: "Create",
		script: func(f *fakes) *stickerbottest.Script { return &f.sets.Script },
		call:   func(ctx context.Context, f *fakes) error { return f.sets.Create(ctx, newSet()) },
		done:   func(f *fakes) bool { return f.sets.Set(setName) != nil },
	}
}

func createPack() op {
	return op{
		method: "CreatePack",
		script: func(f *fakes) *stickerbottest.Script { return &f.repo.Script },
		call: func(ctx context.Context, f *fakes) error {
			_, err := f.repo.CreatePack(ctx, stickerbot.NewPack{User: "u", Kind: stickerbot.KindStickers, Name: setName, Title: "Pack"})
			return err
		},
		done: func(f *fakes) bool { return len(f.repo.Live("u")) == 1 },
	}
}

func refund() op {
	return op{
		method: "Refund",
		script: func(f *fakes) *stickerbottest.Script { return &f.pay.Script },
		call:   func(ctx context.Context, f *fakes) error { return f.pay.Refund(ctx, 1, "ch-1") },
		done:   func(f *fakes) bool { return len(f.pay.Refunded) == 1 },
	}
}

func TestScriptAnswers(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		op         op
		fail, lose error
		clear      bool // scripts fail and lose, then clears both with nil
		cancel     bool
		wantErr    error
		wantDone   bool
	}{
		{name: "set answers normally", op: createSet(), wantDone: true},
		{name: "set fails before effect", op: createSet(), fail: errBoom, wantErr: errBoom},
		{name: "set loses answer after effect", op: createSet(), lose: errBoom, wantErr: errBoom, wantDone: true},
		{name: "set script cleared", op: createSet(), fail: errBoom, lose: errBoom, clear: true, wantDone: true},
		{name: "set done ctx fails before effect", op: createSet(), cancel: true, wantErr: context.Canceled},
		{name: "repo fails before effect", op: createPack(), fail: errBoom, wantErr: errBoom},
		{name: "repo loses answer after effect", op: createPack(), lose: errBoom, wantErr: errBoom, wantDone: true},
		{name: "repo done ctx fails before effect", op: createPack(), cancel: true, wantErr: context.Canceled},
		{name: "refund fails before effect", op: refund(), fail: errBoom, wantErr: errBoom},
		{name: "refund loses answer after effect", op: refund(), lose: errBoom, wantErr: errBoom, wantDone: true},
		{name: "refund script cleared", op: refund(), fail: errBoom, lose: errBoom, clear: true, wantDone: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFakes()
			s := tt.op.script(f)
			if tt.fail != nil {
				s.Fail(tt.op.method, tt.fail)
			}
			if tt.lose != nil {
				s.Lose(tt.op.method, tt.lose)
			}
			if tt.clear {
				s.Fail(tt.op.method, nil)
				s.Lose(tt.op.method, nil)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if tt.cancel {
				cancel()
			}

			err := tt.op.call(ctx, f)

			if tt.wantErr == nil {
				require.NoError(t, err)
			} else {
				require.ErrorIs(t, err, tt.wantErr)
			}
			require.Equal(t, tt.wantDone, tt.op.done(f))
			require.Equal(t, []string{tt.op.method}, s.Calls(), "every attempt is recorded")
		})
	}
}

func TestScriptFailIsPersistent(t *testing.T) {
	t.Parallel()
	sets := stickerbottest.NewFakeSets()
	sets.Fail("Upload", errBoom)
	for range 2 {
		_, err := sets.Upload(t.Context(), 1, []byte("png"))
		require.ErrorIs(t, err, errBoom)
	}
	sets.Fail("Upload", nil)
	_, err := sets.Upload(t.Context(), 1, []byte("png"))
	require.NoError(t, err)
	require.Equal(t, 3, sets.Count("Upload"))
}

func TestScriptCallsInOrder(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	sets := stickerbottest.NewFakeSets()
	sets.Fail("Get", errBoom)
	_, err := sets.Upload(ctx, 1, []byte("png"))
	require.NoError(t, err)
	require.NoError(t, sets.Create(ctx, newSet()))
	require.NoError(t, sets.Add(ctx, 1, setName, stickerbot.InputSticker{Emoji: []string{"🙂"}}))
	_, err = sets.Get(ctx, setName)
	require.ErrorIs(t, err, errBoom)
	require.NoError(t, sets.Add(ctx, 1, setName, stickerbot.InputSticker{Emoji: []string{"🙂"}}))

	require.Equal(t, []string{"Upload", "Create", "Add", "Get", "Add"}, sets.Calls())
	require.Equal(t, 2, sets.Count("Add"))
	require.Equal(t, 1, sets.Count("Get"), "a failed call counts")
	require.Zero(t, sets.Count("DeleteSet"))
}

func TestFakePaymentsRefundsOnce(t *testing.T) {
	t.Parallel()
	pay := &stickerbottest.FakePayments{}
	require.NoError(t, pay.Refund(t.Context(), 1, "ch-1"))
	require.ErrorIs(t, pay.Refund(t.Context(), 1, "ch-1"), stickerbot.ErrAlreadyRefunded)
	require.Equal(t, []string{"ch-1"}, pay.Refunded)
}

func TestGate(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		release  bool // releases the held call; otherwise cancels its ctx
		wantErr  error
		wantDone bool
	}{
		{name: "release lets the call finish", release: true, wantDone: true},
		{name: "cancel ends the wait", wantErr: context.Canceled},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			sets := stickerbottest.NewFakeSets()
			gate := sets.Block("Create")
			t.Cleanup(gate.Release)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			errc := make(chan error, 1)
			go func() { errc <- sets.Create(ctx, newSet()) }()

			waitEntered(t, gate)
			require.Nil(t, sets.Set(setName), "a held call has no effect yet")
			upload := make(chan error, 1)
			go func() {
				_, err := sets.Upload(t.Context(), 1, []byte("png"))
				upload <- err
			}()
			require.NoError(t, waitErr(t, upload), "a held call does not lock the fake")
			if tt.release {
				gate.Release()
				gate.Release()
			} else {
				cancel()
			}

			err := waitErr(t, errc)
			if tt.wantErr == nil {
				require.NoError(t, err)
			} else {
				require.ErrorIs(t, err, tt.wantErr)
			}
			require.Equal(t, tt.wantDone, sets.Set(setName) != nil)
		})
	}
}

func TestGateReleasedPassesLaterCalls(t *testing.T) {
	t.Parallel()
	repo := stickerbottest.NewFakeRepo(time.Now)
	repo.Block("Settings").Release()
	_, err := repo.Settings(t.Context(), "u")
	require.NoError(t, err)
}

func TestScriptIsolatedBetweenFakes(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	scripted, plain := stickerbottest.NewFakeSets(), stickerbottest.NewFakeSets()
	scripted.Fail("Create", errBoom)
	t.Cleanup(scripted.Block("Upload").Release)

	require.NoError(t, plain.Create(ctx, newSet()))
	_, err := plain.Upload(ctx, 1, []byte("png"))
	require.NoError(t, err, "another fake's gate does not hold this one")
	require.ErrorIs(t, scripted.Create(ctx, newSet()), errBoom)
	require.Equal(t, []string{"Create", "Upload"}, plain.Calls())
	require.Equal(t, []string{"Create"}, scripted.Calls())
}

func TestScriptParallelCalls(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	sets := stickerbottest.NewFakeSets()
	require.NoError(t, sets.Create(ctx, newSet()))
	const n = 16
	var wg sync.WaitGroup
	for range n {
		wg.Go(func() {
			sets.Lose("Get", nil)
			if err := sets.Add(ctx, 1, setName, stickerbot.InputSticker{Emoji: []string{"🙂"}}); err != nil {
				t.Error(err)
			}
			_ = sets.Count("Add") // racing reads are the point; the value is checked below
			_ = sets.Calls()
		})
	}
	wg.Wait()
	require.Equal(t, n, sets.Count("Add"))
	require.Len(t, sets.Set(setName).Stickers, n+1)
}

func waitEntered(t *testing.T, g *stickerbottest.Gate) {
	t.Helper()
	select {
	case <-g.Entered():
	case <-time.After(hangGuard):
		require.FailNow(t, "the call never reached the gate")
	}
}

func waitErr(t *testing.T, errc <-chan error) error {
	t.Helper()
	select {
	case err := <-errc:
		return err
	case <-time.After(hangGuard):
		require.FailNow(t, "the call did not return")
		return nil
	}
}
