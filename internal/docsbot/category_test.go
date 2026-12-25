package docsbot_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/docsbottest"
)

func TestCategory_Label(t *testing.T) {
	tests := []struct {
		slug docsbot.Category
		want string
	}{
		{docsbot.CatPassport, "Паспорт и ID"},
		{docsbot.CatCertificates, "Справки"},
		{docsbot.CatWork, "Работа"},
		{docsbot.CatOther, "Другое"},
		{docsbot.CatInbox, "Входящие"},
		{"contracts", "Другое"}, // retired slug
		{"", "Другое"},
	}
	for _, tt := range tests {
		t.Run(string(tt.slug), func(t *testing.T) {
			require.Equal(t, tt.want, tt.slug.Label())
			require.Equal(t, tt.want, tt.slug.FolderName())
		})
	}
}

func TestParseCategory(t *testing.T) {
	for _, c := range docsbot.KnownCategories() {
		got, ok := docsbot.ParseCategory(string(c))
		require.True(t, ok, string(c))
		require.Equal(t, c, got)
	}
	_, ok := docsbot.ParseCategory("edu_work")
	require.False(t, ok)
	require.Equal(t, docsbot.CatOther, docsbot.AllCategories[len(docsbot.AllCategories)-1])
	require.NotContains(t, docsbot.AllCategories, docsbot.CatInbox, "Inbox is not a regular category")
	require.Equal(t, append([]docsbot.Category{docsbot.CatInbox}, docsbot.AllCategories...), docsbot.KnownCategories())
}

func TestService_Catalog_foldsRetiredSlugs(t *testing.T) {
	repo := docsbottest.NewFakeRepo()
	repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusSaved, Title: "a", Category: "contracts"})
	repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusSaved, Title: "b", Category: docsbot.CatOther})
	repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusSaved, Title: "c", Category: docsbot.CatWork})
	repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusSaved, Title: "d", Category: docsbot.CatPassport})
	repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusSaved, Title: "e", Category: docsbot.CatInbox})
	repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusSaved, Title: "f", Category: docsbot.CatInbox})
	repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusPending, Title: "g"})
	svc := docsbottest.NewService(repo, docsbottest.FakeStorage{}, docsbottest.FakeFiles{}, &docsbottest.FakeUploads{Repo: repo}, repo, docsbottest.NewFakeStatus(repo), &docsbottest.FakeSyncs{Repo: repo})

	cat, err := svc.Catalog(t.Context(), user)
	require.NoError(t, err)
	require.Equal(t, []docsbot.CategoryCount{
		{Category: docsbot.CatPassport, Count: 1},
		{Category: docsbot.CatWork, Count: 1},
		{Category: docsbot.CatOther, Count: 2},
	}, cat.Counts, "Inbox is counted apart, never folded into Other")
	require.Equal(t, 2, cat.Inbox)
	require.Equal(t, 6, cat.Total(), "every saved document once")

	page, err := svc.CategoryPage(t.Context(), user, docsbot.CatOther, 1)
	require.NoError(t, err)
	require.Equal(t, 2, page.Total)
	require.Len(t, page.Docs, 2)

	inbox, err := svc.CategoryPage(t.Context(), user, docsbot.CatInbox, 1)
	require.NoError(t, err)
	require.Equal(t, 2, inbox.Total)
	require.Len(t, inbox.Docs, 2)
}

func TestCategory_FolderNames(t *testing.T) {
	want := map[docsbot.Category]string{
		docsbot.CatPassport:     "Паспорт и ID",
		docsbot.CatCertificates: "Справки",
		docsbot.CatInsurance:    "Страховки",
		docsbot.CatRealty:       "Недвижимость",
		docsbot.CatReceipts:     "Чеки и гарантии",
		docsbot.CatAuto:         "Авто",
		docsbot.CatMedical:      "Медицина",
		docsbot.CatTravel:       "Путешествия",
		docsbot.CatEducation:    "Учёба",
		docsbot.CatWork:         "Работа",
		docsbot.CatOther:        "Другое",
	}
	require.Len(t, docsbot.AllCategories, len(want))
	want[docsbot.CatInbox] = "Входящие"
	for _, c := range docsbot.KnownCategories() {
		require.Equal(t, want[c], c.FolderName(), string(c))
		require.Equal(t, c.Label(), c.FolderName(), "folder name and label are one string")
	}
	for _, retired := range []docsbot.Category{"contracts", "edu_work", "nonsense"} {
		require.Equal(t, "Другое", retired.FolderName(), "unknown slug falls back, never panics")
	}
}
