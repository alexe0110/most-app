package docsbot_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/docsbottest"
)

func ids(docs []docsbot.Document) []string {
	out := make([]string, len(docs))
	for i, d := range docs {
		out[i] = d.Title
	}
	return out
}

func TestService_Inline(t *testing.T) {
	const stranger docsbot.UserID = "user-2"
	saved := func(u docsbot.UserID, title string, cat docsbot.Category) docsbot.Document {
		return docsbot.Document{UserID: u, Status: docsbot.StatusSaved, Title: title, Category: cat}
	}

	tests := []struct {
		name       string
		seed       []docsbot.Document
		off        bool
		user       docsbot.UserID
		query      string
		offset     string
		wantState  docsbot.InlineState
		wantTitles []string
		wantNext   string
	}{
		{
			name:       "empty query lists own recent, newest first, never foreign",
			seed:       []docsbot.Document{saved(user, "first", docsbot.CatOther), saved(stranger, "foreign", docsbot.CatOther), saved(user, "second", docsbot.CatOther)},
			user:       user,
			wantTitles: []string{"second", "first"},
		},
		{
			name:       "ranked like the chat search",
			seed:       []docsbot.Document{saved(user, "Полис ОСАГО", docsbot.CatAuto), saved(user, "ОСАГО", docsbot.CatAuto), saved(user, "ОСАГО 2025", docsbot.CatAuto)},
			user:       user,
			query:      "осаго",
			wantTitles: []string{"ОСАГО", "ОСАГО 2025", "Полис ОСАГО"},
		},
		{
			name:       "title match is scoped to the user",
			seed:       []docsbot.Document{saved(user, "ОСАГО полис", docsbot.CatAuto), saved(stranger, "ОСАГО чужой", docsbot.CatAuto)},
			user:       user,
			query:      "осаго",
			wantTitles: []string{"ОСАГО полис"},
		},
		{
			name:       "category label match",
			seed:       []docsbot.Document{saved(user, "scan 1", docsbot.CatPassport), saved(user, "scan 2", docsbot.CatWork), saved(stranger, "scan 3", docsbot.CatPassport)},
			user:       user,
			query:      "паспорт",
			wantTitles: []string{"scan 1"},
		},
		{
			name:       "Inbox label match",
			seed:       []docsbot.Document{saved(user, "scan 1", docsbot.CatInbox), saved(user, "scan 2", docsbot.CatOther), saved(stranger, "scan 3", docsbot.CatInbox)},
			user:       user,
			query:      "входящ",
			wantTitles: []string{"scan 1"},
		},
		{
			name:      "nothing found is still OK",
			seed:      []docsbot.Document{saved(user, "scan", docsbot.CatWork)},
			user:      user,
			query:     "zzz",
			wantState: docsbot.InlineOK,
		},
		{
			name:      "no documents at all",
			seed:      []docsbot.Document{saved(stranger, "foreign", docsbot.CatOther)},
			user:      user,
			wantState: docsbot.InlineEmpty,
		},
		{
			name:      "pending documents do not count",
			seed:      []docsbot.Document{{UserID: user, Status: docsbot.StatusPending, Title: "p"}},
			user:      user,
			wantState: docsbot.InlineEmpty,
		},
		{
			name:      "disabled",
			seed:      []docsbot.Document{saved(user, "a", docsbot.CatOther)},
			off:       true,
			user:      user,
			wantState: docsbot.InlineDisabled,
		},
		{
			name:      "unknown user",
			seed:      []docsbot.Document{saved(stranger, "a", docsbot.CatOther)},
			user:      "",
			wantState: docsbot.InlineUnknown,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := docsbottest.NewFakeRepo()
			for _, d := range tt.seed {
				repo.Seed(d)
			}
			require.NoError(t, repo.SetInlineEnabled(t.Context(), user, !tt.off))
			svc, _ := edgeService(repo, docsbottest.FakeStorage{})

			res, err := svc.Inline(t.Context(), tt.user, tt.query, tt.offset)

			require.NoError(t, err)
			require.Equal(t, tt.wantState, res.State)
			if tt.wantTitles == nil {
				require.Empty(t, res.Docs)
			} else {
				require.Equal(t, tt.wantTitles, ids(res.Docs))
			}
			require.Equal(t, tt.wantNext, res.NextOffset)
		})
	}
}

// inlineRepo is a fake repository whose user turned inline mode on.
func inlineRepo(t *testing.T) *docsbottest.FakeRepo {
	t.Helper()
	repo := docsbottest.NewFakeRepo()
	require.NoError(t, repo.SetInlineEnabled(t.Context(), user, true))
	return repo
}

func TestService_Inline_pagination(t *testing.T) {
	repo := inlineRepo(t)
	for i := range 45 {
		repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusSaved, Title: fmt.Sprintf("doc %02d", i), Category: docsbot.CatOther})
	}
	svc, _ := edgeService(repo, docsbottest.FakeStorage{})

	p1, err := svc.Inline(t.Context(), user, "doc", "")
	require.NoError(t, err)
	require.Len(t, p1.Docs, 20)
	require.NotEmpty(t, p1.NextOffset)
	require.LessOrEqual(t, len(p1.NextOffset), 64, "Telegram caps next_offset at 64 bytes")
	require.Equal(t, "doc 44", p1.Docs[0].Title)

	p2, err := svc.Inline(t.Context(), user, "doc", p1.NextOffset)
	require.NoError(t, err)
	require.Len(t, p2.Docs, 20)
	require.NotEmpty(t, p2.NextOffset)
	require.Equal(t, "doc 24", p2.Docs[0].Title)

	p3, err := svc.Inline(t.Context(), user, "doc", p2.NextOffset)
	require.NoError(t, err)
	require.Len(t, p3.Docs, 5)
	require.Empty(t, p3.NextOffset, "last page has no next offset")

	recent, err := svc.Inline(t.Context(), user, "", "")
	require.NoError(t, err)
	require.Equal(t, []string{"doc 44", "doc 43", "doc 42", "doc 41", "doc 40"}, ids(recent.Docs), "a blank query shows only the newest few")
	require.Empty(t, recent.NextOffset, "and no next page")

	recent, err = svc.Inline(t.Context(), user, "", p1.NextOffset)
	require.NoError(t, err)
	require.Equal(t, "doc 44", recent.Docs[0].Title, "a blank query ignores the offset")
	require.Empty(t, recent.NextOffset)

	// Exactly one full page: no next page.
	repo2 := inlineRepo(t)
	for range 20 {
		repo2.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusSaved, Title: "x", Category: docsbot.CatOther})
	}
	svc2, _ := edgeService(repo2, docsbottest.FakeStorage{})
	full, err := svc2.Inline(t.Context(), user, "x", "")
	require.NoError(t, err)
	require.Len(t, full.Docs, 20)
	require.Empty(t, full.NextOffset)
}

// Telegram sends back the offset we issued, but a client may resend one with
// another query or tamper with it: only an offset issued for this very query
// moves past the first page.
func TestService_Inline_offset(t *testing.T) {
	repo := inlineRepo(t)
	for i := range 45 {
		repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusSaved, Title: fmt.Sprintf("doc %02d", i), Category: docsbot.CatOther})
	}
	svc, _ := edgeService(repo, docsbottest.FakeStorage{})
	first, err := svc.Inline(t.Context(), user, "doc", "")
	require.NoError(t, err)
	next := first.NextOffset // "20.<fingerprint of doc>"
	_, fingerprint, ok := strings.Cut(next, ".")
	require.True(t, ok, next)

	tests := []struct {
		name      string
		query     string
		offset    string
		wantFirst string // title of the first result, "" for none
		wantNext  bool
	}{
		{"issued offset continues", "doc", next, "doc 24", true},
		{"same query in another case continues", "DOC", next, "doc 24", true},
		{"another query starts from the top", "do", next, "doc 44", true},
		{"bare number of the old format starts from the top", "doc", "20", "doc 44", true},
		{"malformed starts from the top", "doc", "abc", "doc 44", true},
		{"empty starts from the top", "doc", "", "doc 44", true},
		{"non-numeric position starts from the top", "doc", "x." + fingerprint, "doc 44", true},
		{"negative position starts from the top", "doc", "-20." + fingerprint, "doc 44", true},
		{"huge position is capped past the end", "doc", "999999999999." + fingerprint, "", false},
		{"position past the end is an empty last page", "doc", "60." + fingerprint, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res, err := svc.Inline(t.Context(), user, tt.query, tt.offset)

			require.NoError(t, err)
			require.Equal(t, docsbot.InlineOK, res.State, "a later page is never «no documents»")
			if tt.wantFirst == "" {
				require.Empty(t, res.Docs)
			} else {
				require.Equal(t, tt.wantFirst, res.Docs[0].Title)
			}
			require.Equal(t, tt.wantNext, res.NextOffset != "")
		})
	}
}

func TestService_Inline_unknownUserReadsNothing(t *testing.T) {
	repo := docsbottest.NewFakeRepo()
	svc, _ := edgeService(repo, docsbottest.FakeStorage{})

	res, err := svc.Inline(t.Context(), "", "q", "")

	require.NoError(t, err)
	require.Equal(t, docsbot.InlineUnknown, res.State)
}

func TestService_SettingsInlineSwitch(t *testing.T) {
	repo := docsbottest.NewFakeRepo()
	svc, _ := edgeService(repo, docsbottest.FakeStorage{})

	view, err := svc.Settings(t.Context(), user)
	require.NoError(t, err)
	require.False(t, view.InlineEnabled, "off until the user turns it on")

	require.NoError(t, svc.SetInlineEnabled(t.Context(), user, true))
	view, err = svc.Settings(t.Context(), user)
	require.NoError(t, err)
	require.True(t, view.InlineEnabled)

	require.NoError(t, svc.SetInlineEnabled(t.Context(), user, false))
	view, err = svc.Settings(t.Context(), user)
	require.NoError(t, err)
	require.False(t, view.InlineEnabled)
}

func TestService_Inline_queryNormalization(t *testing.T) {
	saved := func(title string) docsbot.Document {
		return docsbot.Document{UserID: user, Status: docsbot.StatusSaved, Title: title, Category: docsbot.CatOther}
	}
	tests := []struct {
		name  string
		seed  []docsbot.Document
		query string
		want  []string
	}{
		{"blank query is recent", []docsbot.Document{saved("a"), saved("b")}, "   \t ", []string{"b", "a"}},
		{"query is trimmed", []docsbot.Document{saved("alpha")}, "  alpha ", []string{"alpha"}},
		{"query over 100 runes is truncated", []docsbot.Document{saved(strings.Repeat("я", 100))}, strings.Repeat("я", 500), []string{strings.Repeat("я", 100)}},
		{"category label is case-insensitive", []docsbot.Document{{UserID: user, Status: docsbot.StatusSaved, Title: "scan", Category: docsbot.CatPassport}}, "ПАСПОРТ", []string{"scan"}},
		{"title and category match returns the row once", []docsbot.Document{{UserID: user, Status: docsbot.StatusSaved, Title: "Паспорт папы", Category: docsbot.CatPassport}}, "паспорт", []string{"Паспорт папы"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := inlineRepo(t)
			for _, d := range tt.seed {
				repo.Seed(d)
			}
			svc, _ := edgeService(repo, docsbottest.FakeStorage{})

			res, err := svc.Inline(t.Context(), user, tt.query, "")

			require.NoError(t, err)
			require.Equal(t, docsbot.InlineOK, res.State)
			require.Equal(t, tt.want, ids(res.Docs))
		})
	}
}

func TestService_Inline_boundaries(t *testing.T) {
	for _, n := range []int{19, 20, 21} {
		t.Run(fmt.Sprintf("%d docs", n), func(t *testing.T) {
			repo := inlineRepo(t)
			for range n {
				repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusSaved, Title: "x", Category: docsbot.CatOther})
			}
			svc, _ := edgeService(repo, docsbottest.FakeStorage{})

			res, err := svc.Inline(t.Context(), user, "x", "")

			require.NoError(t, err)
			require.Len(t, res.Docs, min(n, 20))
			if n > 20 {
				require.True(t, strings.HasPrefix(res.NextOffset, "20."), res.NextOffset)
			} else {
				require.Empty(t, res.NextOffset)
			}
		})
	}
}

// errInlineRepo fails the chosen inline-related call.
type errInlineRepo struct {
	*docsbottest.FakeRepo
	failEnabled, failSearch, failRecent, failCount bool
	err                                            error
}

func (r errInlineRepo) InlineEnabled(ctx context.Context, u docsbot.UserID) (bool, error) {
	if r.failEnabled {
		return false, r.err
	}
	return r.FakeRepo.InlineEnabled(ctx, u)
}

func (r errInlineRepo) Search(ctx context.Context, u docsbot.UserID, q docsbot.SearchQuery) ([]docsbot.Document, error) {
	if r.failSearch {
		return nil, r.err
	}
	return r.FakeRepo.Search(ctx, u, q)
}

func (r errInlineRepo) RecentSaved(ctx context.Context, u docsbot.UserID, l int) ([]docsbot.Document, error) {
	if r.failRecent {
		return nil, r.err
	}
	return r.FakeRepo.RecentSaved(ctx, u, l)
}

func (r errInlineRepo) CountSaved(ctx context.Context, u docsbot.UserID) (int, error) {
	if r.failCount {
		return 0, r.err
	}
	return r.FakeRepo.CountSaved(ctx, u)
}

func TestService_Inline_repoErrors(t *testing.T) {
	boom := errors.New("db down")
	tests := []struct {
		name  string
		repo  errInlineRepo
		query string
	}{
		{"inline enabled", errInlineRepo{failEnabled: true}, ""},
		{"inline search", errInlineRepo{failSearch: true}, "q"},
		{"recent saved", errInlineRepo{failRecent: true}, ""},
		{"count saved", errInlineRepo{failCount: true}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.repo.FakeRepo, tt.repo.err = inlineRepo(t), boom // no documents: CountSaved is reached
			svc := docsbottest.NewService(tt.repo, docsbottest.FakeStorage{}, docsbottest.FakeFiles{}, &docsbottest.FakeUploads{Repo: tt.repo.FakeRepo}, tt.repo, docsbottest.NewFakeStatus(tt.repo.FakeRepo), &docsbottest.FakeSyncs{Repo: tt.repo.FakeRepo})

			_, err := svc.Inline(t.Context(), user, tt.query, "")

			require.ErrorIs(t, err, boom)
		})
	}
}

// The chat search and inline mode find the same documents in the same order, over
// all of their pages.
func TestService_Inline_sameOrderAsChat(t *testing.T) {
	repo := inlineRepo(t)
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	titles := []string{"Договор", "Договор займа", "Мой договор", "Договр", "Догвор аренды", "Полис"}
	for i := range 36 {
		repo.Seed(docsbot.Document{
			UserID: user, Status: docsbot.StatusSaved, Category: docsbot.CatOther,
			Title: titles[i%len(titles)], CreatedAt: at.Add(time.Duration(i%4) * time.Minute),
		})
	}
	svc, _ := edgeService(repo, docsbottest.FakeStorage{})

	var chat, inline []docsbot.DocumentID
	for page, more := 1, true; more; page++ {
		found, err := svc.Search(t.Context(), user, "договор", page)
		require.NoError(t, err)
		for _, d := range found.Docs {
			chat = append(chat, d.ID)
		}
		more = found.More
	}
	for offset := ""; ; {
		res, err := svc.Inline(t.Context(), user, "договор", offset)
		require.NoError(t, err)
		for _, d := range res.Docs {
			inline = append(inline, d.ID)
		}
		if offset = res.NextOffset; offset == "" {
			break
		}
	}

	require.Len(t, chat, 30, "every title but «Полис»")
	require.Equal(t, chat, inline)
}
