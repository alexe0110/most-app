package docsbot_test

import (
	"cmp"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/docsbottest"
)

// The chat search ranks like docsbot.SearchQuery says: exact title, prefix,
// substring, category, fuzzy; then similarity, then newest first. Seeds are
// listed oldest first, so a rank that wins does so against recency.
func TestService_Search_ranking(t *testing.T) {
	type seed struct {
		title string
		cat   docsbot.Category
		owner docsbot.UserID
		state docsbot.Status
	}
	doc := func(title string) seed { return seed{title: title, cat: docsbot.CatOther} }
	tests := []struct {
		name  string
		seed  []seed
		query string
		want  []string
	}{
		{
			"exact, prefix, substring, category, fuzzy",
			[]seed{doc("Паспорт"), doc("Паспорт РК"), doc("Мой паспорт"), {title: "scan", cat: docsbot.CatPassport}, doc("Пасспорт"), doc("Договор")},
			"паспорт",
			[]string{"Паспорт", "Паспорт РК", "Мой паспорт", "scan", "Пасспорт"},
		},
		{
			"title and category match is ranked by the title",
			[]seed{{title: "scan", cat: docsbot.CatPassport}, {title: "Паспорт папы", cat: docsbot.CatPassport}},
			"паспорт",
			[]string{"Паспорт папы", "scan"},
		},
		{
			"equal rank: newest first",
			[]seed{doc("Договор аренды"), doc("Договор займа"), doc("Договор купли")},
			"договор",
			[]string{"Договор купли", "Договор займа", "Договор аренды"},
		},
		{
			"fuzzy: more similar first",
			[]seed{doc("Пасспорт"), doc("Паспрот")},
			"паспорт",
			[]string{"Пасспорт", "Паспрот"},
		},
		{
			"typo finds the title",
			[]seed{doc("Паспорт"), doc("Полис")},
			"паспрот",
			[]string{"Паспорт"},
		},
		{
			"typo in one word of a longer title: shorter title first, below the literal match",
			[]seed{doc("Договр с опечаткой"), doc("Договор аренды квартиры"), doc("Договор займа"), doc("Полис")},
			"договр",
			[]string{"Договр с опечаткой", "Договор займа", "Договор аренды квартиры"},
		},
		{
			"three letters do not match a part of a title by similarity",
			[]seed{doc("Договор аренды квартиры"), doc("Год рождения")},
			"дог1",
			nil,
		},
		{
			"«е» finds «ё», in every rank",
			[]seed{doc("Чек 1"), doc("Мой счёт"), doc("Счёт за свет"), doc("СЧЁТ")},
			"счет",
			[]string{"СЧЁТ", "Счёт за свет", "Мой счёт"},
		},
		{
			"composed query, decomposed title",
			[]seed{doc("Сче\u0308т"), doc("Трудово\u0438\u0306 договор")},
			"трудовой",
			[]string{"Трудово\u0438\u0306 договор"},
		},
		{
			"a label with «ё» is found by «е»",
			[]seed{{title: "scan", cat: docsbot.CatEducation}, doc("other")},
			"учеба",
			[]string{"scan"},
		},
		{
			"short name: prefix before substring, no fuzzy",
			[]seed{doc("Справка ИП"), doc("ИП Иванов"), doc("Ипотека"), doc("Пи")},
			"ИП",
			[]string{"Ипотека", "ИП Иванов", "Справка ИП"},
		},
		{
			"percent is literal",
			[]seed{doc("Скидка 100% навсегда"), doc("1000 рублей"), doc(`C:\scans`)},
			"%",
			[]string{"Скидка 100% навсегда"},
		},
		{
			"near numbers are fuzzy matches below the literal one",
			[]seed{doc("Скидка 100% навсегда"), doc("1000 рублей")},
			"100%",
			[]string{"Скидка 100% навсегда", "1000 рублей"},
		},
		{
			"backslash is literal",
			[]seed{doc(`C:\scans`), doc("scans")},
			`\`,
			[]string{`C:\scans`},
		},
		{
			"underscore is literal",
			[]seed{doc("file_name"), doc("fileXname")},
			"e_n",
			[]string{"file_name"},
		},
		{
			"Inbox is found by its label",
			[]seed{{title: "scan", cat: docsbot.CatInbox}, doc("other")},
			"входящ",
			[]string{"scan"},
		},
		{
			"«Другое» also finds a retired slug, at the category rank",
			[]seed{doc("Другой договор"), {title: "old visa", cat: "contracts"}, doc("scan"), {title: "Полис", cat: docsbot.CatAuto}},
			"друг",
			[]string{"Другой договор", "scan", "old visa"},
		},
		{
			"pending and another user's documents are not found",
			[]seed{{title: "Паспорт", state: docsbot.StatusPending, cat: docsbot.CatOther}, {title: "Паспорт", owner: stranger, cat: docsbot.CatPassport}},
			"паспорт",
			nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := docsbottest.NewFakeRepo()
			created := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
			for i, s := range tt.seed {
				repo.Seed(docsbot.Document{
					UserID: cmp.Or(s.owner, user), Status: cmp.Or(s.state, docsbot.StatusSaved),
					Title: s.title, Category: s.cat, CreatedAt: created.Add(time.Duration(i) * time.Minute),
				})
			}
			svc, _ := edgeService(repo, docsbottest.FakeStorage{})

			found, err := svc.Search(t.Context(), user, tt.query, 1)

			require.NoError(t, err)
			require.Equal(t, tt.want, titlesOrNil(found.Docs))
		})
	}
}

// Equal rank and creation time still give one order, by id, so pages neither
// repeat nor skip a document.
func TestService_Search_tiesByID(t *testing.T) {
	repo := docsbottest.NewFakeRepo()
	created := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, id := range []docsbot.DocumentID{"doc-a", "doc-c", "doc-b"} {
		repo.Seed(docsbot.Document{ID: id, UserID: user, Status: docsbot.StatusSaved, Title: "Чек", Category: docsbot.CatOther, CreatedAt: created})
	}
	svc, _ := edgeService(repo, docsbottest.FakeStorage{})

	found, err := svc.Search(t.Context(), user, "чек", 1)

	require.NoError(t, err)
	got := make([]docsbot.DocumentID, len(found.Docs))
	for i, d := range found.Docs {
		got[i] = d.ID
	}
	require.Equal(t, []docsbot.DocumentID{"doc-c", "doc-b", "doc-a"}, got)
}

// titlesOrNil lists the titles of docs, nil for none.
func titlesOrNil(docs []docsbot.Document) []string {
	if len(docs) == 0 {
		return nil
	}
	return ids(docs)
}
