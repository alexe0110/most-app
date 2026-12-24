package stickerbot_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/stickerbot"
)

const attribution = " @" + bot

var stranger = stickerbot.User{ID: "user-2", TgID: 202}

// namedPack makes alice a sticker pack titled title, as /newpack does.
func (e *env) namedPack(t *testing.T, title string) stickerbot.Pack {
	t.Helper()
	_, err := e.svc.StartNewPack(t.Context(), alice, title)
	require.NoError(t, err)
	added, err := e.svc.AddSticker(t.Context(), alice, pic("a"), smile)
	require.NoError(t, err)
	return added.Pack
}

func (e *env) setPro(on bool) {
	s := stickerbot.Settings{NextTitle: e.repo.SettingsByUser[alice.ID].NextTitle}
	if on {
		s.ProUntil = e.clock().Add(day)
	}
	e.repo.SettingsByUser[alice.ID] = s
}

func TestStartRenameTakesTelegramsTitle(t *testing.T) {
	t.Parallel()
	boom := errors.New("boom")
	const stored, edited = "Коты" + attribution, "Коты из @Stickers"
	tests := []struct {
		name       string
		user       stickerbot.User
		setup      func(e *env, p stickerbot.Pack)
		want       error
		title      string // shown to the user
		wantStored []string
	}{
		{name: "same title", user: alice, setup: func(*env, stickerbot.Pack) {}, title: stored, wantStored: []string{stored}},
		{
			name: "renamed in @Stickers", user: alice,
			setup: func(e *env, p stickerbot.Pack) { e.sets.Sets[p.Name].Title = edited },
			title: edited, wantStored: []string{edited},
		},
		{
			name: "renamed in @Stickers, not stored", user: alice,
			setup: func(e *env, p stickerbot.Pack) {
				e.sets.Sets[p.Name].Title = edited
				e.repo.Fail("SetPackTitle", boom)
			},
			title: edited, wantStored: []string{stored},
		},
		{
			name: "telegram does not answer", user: alice,
			setup: func(e *env, _ stickerbot.Pack) { e.sets.Fail("Get", boom) },
			title: stored, wantStored: []string{stored},
		},
		{
			name: "set deleted in @Stickers", user: alice,
			setup: func(e *env, p stickerbot.Pack) { delete(e.sets.Sets, p.Name) }, want: stickerbot.ErrSetGone,
		},
		{
			name: "another user's pack", user: stranger, setup: func(*env, stickerbot.Pack) {},
			want: stickerbot.ErrNotFound, wantStored: []string{stored},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := defaultEnv()
			p := e.namedPack(t, "Коты")
			tt.setup(e, p)

			got, err := e.svc.StartRename(t.Context(), tt.user, p.ID)

			require.ErrorIs(t, err, tt.want)
			if tt.want == nil {
				require.Equal(t, tt.title, got.Title)
			}
			require.Equal(t, tt.wantStored, titles(e.repo.Live(alice.ID)))
		})
	}
}

func titles(ps []stickerbot.Pack) []string {
	var out []string
	for _, p := range ps {
		out = append(out, p.Title)
	}
	return out
}

func TestPreviewRename(t *testing.T) {
	t.Parallel()
	const old = "Коты" + attribution
	room := stickerbot.MaxTitleLen - len(attribution)
	tests := []struct {
		name  string
		pro   bool
		typed string
		want  string
		err   error
	}{
		{name: "free keeps the bot's name", typed: "Псы", want: "Псы" + attribution},
		{name: "pro drops it", pro: true, typed: "Псы", want: "Псы"},
		{name: "pro drops it from the same title", pro: true, typed: "Коты", want: "Коты"},
		{name: "spaces are joined", typed: "  Псы \n и  коты ", want: "Псы и коты" + attribution},
		{name: "free cuts a full-length title", typed: strings.Repeat("я", 64), want: strings.Repeat("я", room) + attribution},
		{name: "free keeps the number of a cut title", typed: strings.Repeat("я", 59) + " 2024", want: strings.Repeat("я", room-5) + " 2024" + attribution},
		{name: "pro keeps a full-length title", pro: true, typed: strings.Repeat("я", 64), want: strings.Repeat("я", 64)},
		{name: "typed bot name is not doubled", typed: "Псы @" + bot, want: "Псы" + attribution},
		{name: "in any case and twice", typed: "Псы @Most_Stickers_BOT @" + bot, want: "Псы" + attribution},
		{name: "pro drops the typed bot name", pro: true, typed: "Псы @" + bot, want: "Псы"},
		{name: "a full-length title before the bot name", typed: strings.Repeat("я", 64) + attribution, want: strings.Repeat("я", room) + attribution},
		{name: "another bot's name stays", typed: "Псы @other_bot", want: "Псы @other_bot" + attribution},
		{name: "the bot name inside a title stays", typed: "Псы @" + bot + " и коты", want: "Псы @" + bot + " и коты" + attribution},
		{name: "markup is plain text", typed: `<b>Псы</b> & "коты"`, want: `<b>Псы</b> & "коты"` + attribution},
		{name: "zero-width characters are kept", typed: "Пс\u200bы", want: "Пс\u200bы" + attribution},
		{name: "free keeps a title that just fits", typed: strings.Repeat("я", room), want: strings.Repeat("я", room) + attribution},
		{name: "only the bot name", typed: "@" + bot, err: stickerbot.ErrBadTitle},
		{name: "empty", typed: " \n ", err: stickerbot.ErrBadTitle},
		{name: "too long", typed: strings.Repeat("я", 65), err: stickerbot.ErrBadTitle},
		{name: "unchanged", typed: "Коты", err: stickerbot.ErrSameTitle},
		{name: "unchanged with the bot name", typed: old, err: stickerbot.ErrSameTitle},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := defaultEnv()
			p := e.namedPack(t, "Коты")
			e.setPro(tt.pro)

			got, err := e.svc.PreviewRename(t.Context(), alice, p.ID, p.Title, tt.typed)

			require.ErrorIs(t, err, tt.err)
			require.Equal(t, tt.want, got.Title)
			require.LessOrEqual(t, len([]rune(got.Title)), stickerbot.MaxTitleLen)
			if tt.err == nil {
				require.Equal(t, old, got.Old)
				require.Equal(t, !tt.pro, got.Room.Attributed)
			}
			require.Zero(t, e.sets.Count("SetTitle"))
			require.Zero(t, e.repo.Count("SetPackTitle"))
		})
	}
}

// The stored title may lag behind Telegram's: then asking for the stored one is
// a real change.
func TestPreviewRenameToStaleStoredTitle(t *testing.T) {
	t.Parallel()
	e := defaultEnv()
	p := e.namedPack(t, "Коты")
	e.sets.Sets[p.Name].Title = "Псы"

	got, err := e.svc.PreviewRename(t.Context(), alice, p.ID, p.Title, "Коты")

	require.NoError(t, err)
	require.Equal(t, "Псы", got.Old)
	require.Equal(t, "Коты"+attribution, got.Title)

	e.sets.Fail("Get", errors.New("boom"))
	_, err = e.svc.PreviewRename(t.Context(), alice, p.ID, p.Title, "Псы")
	require.NoError(t, err, "unread, the rename is still offered")
}

// Storing the title read from Telegram may have failed: the user is told of the
// one they were shown, also when the plan changes before the save.
func TestRenameKeepsTheShownTitle(t *testing.T) {
	t.Parallel()
	const shown = "Коты из @Stickers"
	for _, typed := range []string{"Псы", "Коты"} { // «Коты» is the stored title
		t.Run(typed, func(t *testing.T) {
			t.Parallel()
			e := defaultEnv()
			p := e.namedPack(t, "Коты")
			e.sets.Sets[p.Name].Title = shown

			pr, err := e.svc.PreviewRename(t.Context(), alice, p.ID, shown, typed)

			require.NoError(t, err)
			require.Equal(t, typed+attribution, pr.Title)
			require.Equal(t, shown, pr.Old)
			e.setPro(true)
			got, err := e.svc.Rename(t.Context(), alice, pr.Rename)
			require.NoError(t, err)
			require.Equal(t, typed, got.Again.Title)
			require.Equal(t, shown, got.Again.Old)
		})
	}
}

func TestRename(t *testing.T) {
	t.Parallel()
	boom, limited := errors.New("boom"), &stickerbot.RateLimitedError{RetryAfter: 5}
	const old, asked = "Коты" + attribution, "Псы" + attribution
	tests := []struct {
		name     string
		user     stickerbot.User
		setup    func(e *env, p stickerbot.Pack)
		want     error
		again    string // the title of the new preview, if the plan changed
		telegram string // the title after; "" if the set is gone
		stored   []string
		calls    map[string]int // FakeSets calls of the rename itself
	}{
		{name: "renamed", telegram: asked, stored: []string{asked}, calls: map[string]int{"SetTitle": 1, "Get": 0}},
		{
			name: "another user's pack", user: stranger, want: stickerbot.ErrNotFound,
			telegram: old, stored: []string{old}, calls: map[string]int{"SetTitle": 0},
		},
		{
			name: "pack deleted meanwhile",
			setup: func(e *env, p stickerbot.Pack) {
				require.NoError(t, e.repo.DeletePack(context.Background(), alice.ID, p.ID))
			},
			want: stickerbot.ErrNotFound, telegram: old, calls: map[string]int{"SetTitle": 0},
		},
		{
			name:     "telegram renamed, the database did not",
			setup:    func(e *env, _ stickerbot.Pack) { e.repo.Fail("SetPackTitle", boom) },
			telegram: asked, stored: []string{old},
		},
		{
			name:     "answer lost, the set reads as renamed",
			setup:    func(e *env, _ stickerbot.Pack) { e.sets.Lose("SetTitle", context.DeadlineExceeded) },
			telegram: asked, stored: []string{asked}, calls: map[string]int{"SetTitle": 1, "Get": 1},
		},
		{
			name: "refused as already renamed",
			setup: func(e *env, p stickerbot.Pack) {
				e.sets.Sets[p.Name].Title = asked
				e.sets.Fail("SetTitle", stickerbot.ErrRejected)
			},
			telegram: asked, stored: []string{asked},
		},
		{
			name:  "timed out, the set reads as before",
			setup: func(e *env, _ stickerbot.Pack) { e.sets.Fail("SetTitle", context.DeadlineExceeded) },
			want:  context.DeadlineExceeded, telegram: old, stored: []string{old}, calls: map[string]int{"SetTitle": 1},
		},
		{
			name: "answer lost and the set cannot be read",
			setup: func(e *env, _ stickerbot.Pack) {
				e.sets.Lose("SetTitle", boom)
				e.sets.Fail("Get", boom)
			},
			want: boom, telegram: asked, stored: []string{old},
		},
		{
			name:  "rate limited: not read back",
			setup: func(e *env, _ stickerbot.Pack) { e.sets.Fail("SetTitle", limited) },
			want:  limited, telegram: old, stored: []string{old}, calls: map[string]int{"Get": 0},
		},
		{
			name:  "set gone: the pack is forgotten",
			setup: func(e *env, p stickerbot.Pack) { delete(e.sets.Sets, p.Name) },
			want:  stickerbot.ErrSetGone,
		},
		{
			name:  "telegram says gone but the set is there",
			setup: func(e *env, _ stickerbot.Pack) { e.sets.Fail("SetTitle", stickerbot.ErrSetGone) },
			want:  stickerbot.ErrTitleRejected, telegram: old, stored: []string{old},
		},
		{
			name: "telegram says gone and the set cannot be read",
			setup: func(e *env, _ stickerbot.Pack) {
				e.sets.Fail("SetTitle", stickerbot.ErrSetGone)
				e.sets.Fail("Get", boom)
			},
			want: boom, telegram: old, stored: []string{old},
		},
		{
			name:  "refused",
			setup: func(e *env, _ stickerbot.Pack) { e.sets.Fail("SetTitle", stickerbot.ErrRejected) },
			want:  stickerbot.ErrTitleRejected, telegram: old, stored: []string{old}, calls: map[string]int{"SetTitle": 1},
		},
		{
			name:  "pro bought after the preview",
			setup: func(e *env, _ stickerbot.Pack) { e.setPro(true) },
			again: "Псы", telegram: old, stored: []string{old}, calls: map[string]int{"SetTitle": 0},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := defaultEnv()
			p := e.namedPack(t, "Коты")
			_, err := e.svc.StartNewPack(t.Context(), alice, "Следующий")
			require.NoError(t, err)
			pr, err := e.svc.PreviewRename(t.Context(), alice, p.ID, p.Title, "Псы")
			require.NoError(t, err)
			require.Equal(t, asked, pr.Title)
			if tt.setup != nil {
				tt.setup(e, p)
			}
			user := alice
			if tt.user.ID != "" {
				user = tt.user
			}
			before := len(e.sets.Calls())

			got, err := e.svc.Rename(t.Context(), user, pr.Rename)

			require.ErrorIs(t, err, tt.want)
			switch {
			case tt.want != nil:
				require.Equal(t, stickerbot.Renamed{}, got)
			case tt.again != "":
				require.Equal(t, tt.again, got.Again.Title)
			default:
				want := p
				want.Title = asked
				require.Equal(t, stickerbot.Renamed{Pack: want}, got, "only the title changes")
			}
			if set := e.sets.Set(p.Name); tt.telegram == "" {
				require.Nil(t, set)
			} else {
				require.Equal(t, tt.telegram, set.Title)
			}
			live := e.repo.Live(alice.ID)
			require.Equal(t, tt.stored, titles(live))
			for _, q := range live {
				q.Title = p.Title
				require.Equal(t, p, q, "name, count and the current flag stay")
			}
			require.Equal(t, "Следующий", e.repo.SettingsByUser[alice.ID].NextTitle)
			calls := map[string]int{}
			for _, method := range e.sets.Calls()[before:] {
				calls[method]++
			}
			for method, n := range tt.calls {
				require.Equal(t, n, calls[method], method)
			}
		})
	}
}

func TestRenameAfterProExpired(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, typed string
		again       string
		want        error
	}{
		{name: "another title", typed: "Псы", again: "Псы" + attribution},
		{name: "the current title with the bot's name", typed: "Коты", want: stickerbot.ErrSameTitle},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := defaultEnv()
			p := e.namedPack(t, "Коты")
			e.setPro(true)
			pr, err := e.svc.PreviewRename(t.Context(), alice, p.ID, p.Title, tt.typed)
			require.NoError(t, err)
			e.advance(2 * day)

			got, err := e.svc.Rename(t.Context(), alice, pr.Rename)

			require.ErrorIs(t, err, tt.want)
			require.Zero(t, e.sets.Count("SetTitle"))
			if tt.want != nil {
				return
			}
			require.Equal(t, tt.again, got.Again.Title)
			got, err = e.svc.Rename(t.Context(), alice, got.Again.Rename)
			require.NoError(t, err)
			require.Equal(t, tt.again, got.Pack.Title)
		})
	}
}
