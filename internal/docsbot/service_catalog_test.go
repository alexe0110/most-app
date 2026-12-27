package docsbot_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/docsbottest"
)

func TestService_Search_hugeAndOddQueries(t *testing.T) {
	repo := docsbottest.NewFakeRepo()
	svc, _ := edgeService(repo, docsbottest.FakeStorage{})
	for _, q := range []string{"%", "_", `\`, "😀😀", "ДОГОВОР"} {
		found, err := svc.Search(t.Context(), user, q, 1)
		require.NoError(t, err, q)
		require.False(t, found.BlankQuery, q)
	}
}

// searchSpy records the search that reaches the repository.
type searchSpy struct {
	*docsbottest.FakeRepo
	calls int
	query docsbot.SearchQuery
}

func (s *searchSpy) Search(ctx context.Context, user docsbot.UserID, q docsbot.SearchQuery) ([]docsbot.Document, error) {
	s.calls++
	s.query = q
	return s.FakeRepo.Search(ctx, user, q)
}

func TestService_Search_normalizesQuery(t *testing.T) {
	tests := []struct {
		name      string
		query     string
		wantBlank bool
		wantQuery string
		wantFuzzy bool
		wantWord  bool
		wantCats  []docsbot.Category
	}{
		{"trimmed", "  паспорт \n", false, "паспорт", true, true, []docsbot.Category{docsbot.CatPassport}},
		{"empty", "", true, "", false, false, nil},
		{"only spaces", "  \t\n ", true, "", false, false, nil},
		{"cut to 100 runes", strings.Repeat("я", 10_000), false, strings.Repeat("я", 100), true, true, nil},
		{"emoji counted as runes", strings.Repeat("😀", 150), false, strings.Repeat("😀", 100), true, false, nil},
		{"exactly 100 is kept", strings.Repeat("a", 100), false, strings.Repeat("a", 100), true, true, nil},
		{"metacharacters pass through unchanged", `100%_\`, false, `100%_\`, true, false, nil},
		{"two runes are not fuzzy", "ИП", false, "ИП", false, false, nil},
		{"two emoji are not fuzzy", "😀😀", false, "😀😀", false, false, nil},
		{"three runes are fuzzy", "ОАО", false, "ОАО", true, false, nil},
		{"category label part, any case", "ВХОДЯЩ", false, "ВХОДЯЩ", true, true, []docsbot.Category{docsbot.CatInbox}},
		{"inside a word is no category", "ки", false, "ки", false, false, nil},
		{"one rune is no category", "и", false, "и", false, false, nil},
		{"word of a label", "гаран", false, "гаран", true, true, []docsbot.Category{docsbot.CatReceipts}},
		{"start of a multi-word label", "чеки и", false, "чеки и", true, true, []docsbot.Category{docsbot.CatReceipts}},
		{"three letters match no part of a title", "код1", false, "код1", true, false, nil},
		{"digits are no word", "2026", false, "2026", true, false, nil},
		{"«е» for «ё» in a label", "учеба", false, "учеба", true, true, []docsbot.Category{docsbot.CatEducation}},
		{"«ё» in a label, any case", "УЧЁ", false, "УЧЁ", true, false, []docsbot.Category{docsbot.CatEducation}},
		{"decomposed «ё» in a label", "уче\u0308ба", false, "уче\u0308ба", true, true, []docsbot.Category{docsbot.CatEducation}},
		{"a decomposed letter is one", "ме\u0308", false, "ме\u0308", false, false, []docsbot.Category{docsbot.CatMedical}},
		{"two-rune word prefix", "Ме", false, "Ме", false, false, []docsbot.Category{docsbot.CatMedical}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			spy := &searchSpy{FakeRepo: docsbottest.NewFakeRepo()}
			svc := docsbottest.NewService(spy, docsbottest.FakeStorage{}, docsbottest.FakeFiles{}, &docsbottest.FakeUploads{Repo: spy.FakeRepo}, spy, docsbottest.NewFakeStatus(spy.FakeRepo), &docsbottest.FakeSyncs{Repo: spy.FakeRepo})

			found, err := svc.Search(t.Context(), user, tt.query, 1)

			require.NoError(t, err)
			require.Equal(t, tt.wantBlank, found.BlankQuery)
			if tt.wantBlank {
				require.Zero(t, spy.calls, "a blank query must not hit the repository")
				return
			}
			require.Equal(t, docsbot.SearchQuery{Text: tt.wantQuery, Cats: tt.wantCats, Fuzzy: tt.wantFuzzy, FuzzyWord: tt.wantWord, Limit: 11}, spy.query, "a page and one more")
			require.Equal(t, tt.wantQuery, found.Query)
		})
	}
}

func TestService_Card_backedUpHasNoFolderLink(t *testing.T) {
	repo := docsbottest.NewFakeRepo()
	repo.Folders = map[docsbot.Category]string{docsbot.CatAuto: "folder-1"}
	backed := repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusSaved, Category: docsbot.CatAuto,
		BackupStatus: docsbot.BackupBackedUp, RemoteID: "file-1"})
	tgOnly := repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusSaved, Category: docsbot.CatAuto})
	svc := docsbottest.NewService(repo, docsbottest.FakeStorage{}, docsbottest.FakeFiles{}, &docsbottest.FakeUploads{Repo: repo}, repo, docsbottest.NewFakeStatus(repo), &docsbottest.FakeSyncs{Repo: repo})

	card, err := svc.Card(t.Context(), user, backed.ID)
	require.NoError(t, err)
	require.Empty(t, card.CategoryFolderID)

	card, err = svc.Card(t.Context(), user, tgOnly.ID)
	require.NoError(t, err)
	require.Equal(t, "folder-1", card.CategoryFolderID)
}

func TestService_CategoryPage_paginates(t *testing.T) {
	repo := docsbottest.NewFakeRepo()
	for i := 0; i < 25; i++ {
		repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusSaved, Category: docsbot.CatReceipts})
	}
	svc := docsbottest.NewService(repo, docsbottest.FakeStorage{}, docsbottest.FakeFiles{}, &docsbottest.FakeUploads{Repo: repo}, repo, docsbottest.NewFakeStatus(repo), &docsbottest.FakeSyncs{Repo: repo})

	page, err := svc.CategoryPage(t.Context(), user, docsbot.CatReceipts, 2)
	require.NoError(t, err)
	require.Equal(t, 25, page.Total)
	require.Equal(t, 3, page.Pages)
	require.Equal(t, 2, page.Page)
	require.Len(t, page.Docs, 10)

	// An out-of-range page is clamped to the last one.
	last, err := svc.CategoryPage(t.Context(), user, docsbot.CatReceipts, 99)
	require.NoError(t, err)
	require.Equal(t, 3, last.Page)
	require.Len(t, last.Docs, 5)
}

func TestService_Search(t *testing.T) {
	repo := docsbottest.NewFakeRepo()
	repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusSaved, Title: "Паспорт РК"})
	repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusSaved, Title: "Договор аренды"})
	svc := docsbottest.NewService(repo, docsbottest.FakeStorage{}, docsbottest.FakeFiles{}, &docsbottest.FakeUploads{Repo: repo}, repo, docsbottest.NewFakeStatus(repo), &docsbottest.FakeSyncs{Repo: repo})

	found, err := svc.Search(t.Context(), user, "паспорт", 1)
	require.NoError(t, err)
	require.Len(t, found.Docs, 1)
	require.Equal(t, "Паспорт РК", found.Docs[0].Title)
}

// Search pages like the catalog, but tells only whether more matches exist; a
// page past the last match (a stale button) shows the first page.
func TestService_Search_pages(t *testing.T) {
	tests := []struct {
		name     string
		matches  int
		page     int
		wantPage int
		wantDocs int
		wantMore bool
		wantFrom int
	}{
		{"first page of 25 has more", 25, 1, 1, 10, true, 1},
		{"middle page", 25, 2, 2, 10, true, 11},
		{"last page has the rest", 25, 3, 3, 5, false, 21},
		{"a stale page past the end shows the first", 25, 4, 1, 10, true, 1},
		{"a forged huge page shows the first", 25, 1 << 40, 1, 10, true, 1},
		{"page zero is the first", 25, 0, 1, 10, true, 1},
		{"exactly one page has no more", 10, 1, 1, 10, false, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := docsbottest.NewFakeRepo()
			for i := range tt.matches {
				repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusSaved, Title: fmt.Sprintf("Чек %d", i)})
			}
			svc := docsbottest.NewService(repo, docsbottest.FakeStorage{}, docsbottest.FakeFiles{}, &docsbottest.FakeUploads{Repo: repo}, repo, docsbottest.NewFakeStatus(repo), &docsbottest.FakeSyncs{Repo: repo})

			found, err := svc.Search(t.Context(), user, "чек", tt.page)

			require.NoError(t, err)
			require.Equal(t, [3]int{tt.wantPage, tt.wantDocs, tt.wantFrom}, [3]int{found.Page, len(found.Docs), found.From()}, "page, docs, from")
			require.Equal(t, tt.wantMore, found.More)
		})
	}
}

// Finding a document does not depend on the cloud: neither the search nor the
// catalog asks about the connection.
func TestService_listsWithoutConnectionStatus(t *testing.T) {
	repo := docsbottest.NewFakeRepo()
	repo.ChosenErr = errors.New("connection status down")
	repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusSaved, Category: docsbot.CatPassport, Title: "Паспорт"})
	svc := docsbottest.NewService(repo, docsbottest.FakeStorage{}, docsbottest.FakeFiles{}, &docsbottest.FakeUploads{Repo: repo}, repo, docsbottest.NewFakeStatus(repo), &docsbottest.FakeSyncs{Repo: repo})

	found, err := svc.Search(t.Context(), user, "паспорт", 1)
	require.NoError(t, err)
	require.Len(t, found.Docs, 1)

	cat, err := svc.Catalog(t.Context(), user)
	require.NoError(t, err)
	require.Equal(t, 1, cat.Total())
}

func TestService_folderLinks(t *testing.T) {
	tests := []struct {
		name    string
		chosen  docsbot.Provider // "" keeps Google
		folders map[docsbot.Category]string
		want    string
	}{
		{"known folder", "", map[docsbot.Category]string{docsbot.CatReceipts: "folder-1"}, "folder-1"},
		{"no folder yet", "", nil, ""},
		{"other category only", "", map[docsbot.Category]string{docsbot.CatAuto: "folder-2"}, ""},
		{"folder of the chosen cloud", docsbot.ProviderYandex, map[docsbot.Category]string{docsbot.CatReceipts: "folder-1"}, "folder-1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := docsbottest.NewFakeRepo()
			repo.Folders = tt.folders
			if tt.chosen == docsbot.ProviderYandex {
				repo.Chosen, repo.YandexFolders = tt.chosen, tt.folders
				repo.Folders = map[docsbot.Category]string{docsbot.CatReceipts: "google-folder"}
			}
			doc := repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusSaved, Category: docsbot.CatReceipts})
			svc := docsbottest.NewCloudsService(repo, docsbottest.TwoClouds(docsbottest.FakeStorage{}, docsbottest.FakeStorage{}), docsbottest.Ports{
				Files: docsbottest.FakeFiles{}, Uploads: &docsbottest.FakeUploads{Repo: repo}, Folders: repo, Status: docsbottest.NewFakeStatus(repo), Syncs: &docsbottest.FakeSyncs{Repo: repo},
			})

			wantChosen := docsbot.ProviderGoogle
			if tt.chosen != "" {
				wantChosen = tt.chosen
			}

			card, err := svc.Card(t.Context(), user, doc.ID)
			require.NoError(t, err)
			require.Equal(t, tt.want, card.CategoryFolderID)
			require.Equal(t, wantChosen, card.Chosen, "the folder's cloud, connected or not")

			page, err := svc.CategoryPage(t.Context(), user, docsbot.CatReceipts, 1)
			require.NoError(t, err)
			require.Equal(t, tt.want, page.FolderID)
			require.Equal(t, wantChosen, page.Chosen)
		})
	}
}

type failingFolders struct {
	docsbot.Folders
	err error
}

func (f failingFolders) CategoryFolderID(context.Context, docsbot.UserID, docsbot.Provider, docsbot.AccountKey, docsbot.Category) (string, bool, error) {
	return "", false, f.err
}

func TestService_folderLinks_error(t *testing.T) {
	boom := errors.New("boom")
	repo := docsbottest.NewFakeRepo()
	doc := repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusSaved, Category: docsbot.CatReceipts})
	svc := docsbottest.NewService(repo, docsbottest.FakeStorage{}, docsbottest.FakeFiles{}, &docsbottest.FakeUploads{Repo: repo}, failingFolders{Folders: repo, err: boom}, docsbottest.NewFakeStatus(repo), &docsbottest.FakeSyncs{Repo: repo})

	_, err := svc.Card(t.Context(), user, doc.ID)
	require.ErrorIs(t, err, boom)

	_, err = svc.CategoryPage(t.Context(), user, docsbot.CatReceipts, 1)
	require.ErrorIs(t, err, boom)
}

func TestService_Card_pendingNoFolder(t *testing.T) {
	repo := docsbottest.NewFakeRepo()
	repo.Folders = map[docsbot.Category]string{docsbot.CatReceipts: "folder-1"}
	doc := repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusPending, Title: "x", TgFileUniqueID: "u"})
	svc := docsbottest.NewService(repo, docsbottest.FakeStorage{}, docsbottest.FakeFiles{}, &docsbottest.FakeUploads{Repo: repo}, repo, docsbottest.NewFakeStatus(repo), &docsbottest.FakeSyncs{Repo: repo})

	card, err := svc.Card(t.Context(), user, doc.ID)
	require.NoError(t, err)
	require.Empty(t, card.CategoryFolderID)
}

func TestService_Search_keepsQueryForTheNothingFoundText(t *testing.T) {
	repo := docsbottest.NewFakeRepo()
	svc := docsbottest.NewService(repo, docsbottest.FakeStorage{}, docsbottest.FakeFiles{}, &docsbottest.FakeUploads{Repo: repo}, repo, docsbottest.NewFakeStatus(repo), &docsbottest.FakeSyncs{Repo: repo})

	found, err := svc.Search(t.Context(), user, "  Страховка  ", 1)

	require.NoError(t, err)
	require.Empty(t, found.Docs)
	require.NotEmpty(t, found.Query)
	require.NotContains(t, found.Query, "  ", "the query is shown back to the user, trimmed")

	huge, err := svc.Search(t.Context(), user, strings.Repeat("я", 5000), 1)
	require.NoError(t, err)
	require.LessOrEqual(t, utf8.RuneCountInString(huge.Query), 100, "an echoed query must fit a Telegram message")
}
