//go:build integration

package postgres_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
)

// SearchDocuments ranks like docsbot.SearchQuery says, and like the fake:
// exact title, prefix, substring, category, fuzzy; then similarity, then newest
// first. Seeds are listed oldest first, so a rank that wins does so against
// recency.
func TestSearch_ranking(t *testing.T) {
	type seed struct {
		title   string
		cat     docsbot.Category
		pending bool // left without a category
		foreign bool // another user's
	}
	doc := func(title string) seed { return seed{title: title, cat: docsbot.CatOther} }
	tests := []struct {
		name string
		seed []seed
		q    docsbot.SearchQuery
		want []string
	}{
		{
			"exact, prefix, substring, category, fuzzy",
			[]seed{doc("Паспорт"), doc("Паспорт РК"), doc("Мой паспорт"), {title: "scan", cat: docsbot.CatPassport}, doc("Пасспорт"), doc("Договор")},
			docsbot.SearchQuery{Text: "паспорт", Cats: []docsbot.Category{docsbot.CatPassport}, Fuzzy: true},
			[]string{"Паспорт", "Паспорт РК", "Мой паспорт", "scan", "Пасспорт"},
		},
		{
			"exact title ignores case",
			[]seed{doc("ОСАГО 2025"), doc("осаго")},
			docsbot.SearchQuery{Text: "ОСАГО", Fuzzy: true},
			[]string{"осаго", "ОСАГО 2025"},
		},
		{
			"equal rank: newest first",
			[]seed{doc("Договор аренды"), doc("Договор займа"), doc("Договор купли")},
			docsbot.SearchQuery{Text: "договор", Fuzzy: true},
			[]string{"Договор купли", "Договор займа", "Договор аренды"},
		},
		{
			"fuzzy: more similar first",
			[]seed{doc("Пасспорт"), doc("Паспрот")},
			docsbot.SearchQuery{Text: "паспорт", Fuzzy: true},
			[]string{"Пасспорт", "Паспрот"},
		},
		{
			"typo finds the title",
			[]seed{doc("Паспорт"), doc("Полис")},
			docsbot.SearchQuery{Text: "паспрот", Fuzzy: true},
			[]string{"Паспорт"},
		},
		{
			"without fuzzy a typo finds nothing",
			[]seed{doc("Паспорт")},
			docsbot.SearchQuery{Text: "паспрот"},
			nil,
		},
		{
			"short name: prefix before substring",
			[]seed{doc("Справка ИП"), doc("ИП Иванов"), doc("Ипотека")},
			docsbot.SearchQuery{Text: "ИП"},
			[]string{"Ипотека", "ИП Иванов", "Справка ИП"},
		},
		{
			"percent is literal",
			[]seed{doc("Скидка 100% навсегда"), doc("1000 рублей")},
			docsbot.SearchQuery{Text: "%"},
			[]string{"Скидка 100% навсегда"},
		},
		{
			"near numbers are fuzzy matches below the literal one",
			[]seed{doc("Скидка 100% навсегда"), doc("1000 рублей")},
			docsbot.SearchQuery{Text: "100%", Fuzzy: true},
			[]string{"Скидка 100% навсегда", "1000 рублей"},
		},
		{
			"underscore is literal, also in the prefix rank",
			[]seed{doc("fileXname"), doc("file_name")},
			docsbot.SearchQuery{Text: "file_", Fuzzy: true},
			[]string{"file_name", "fileXname"},
		},
		{
			"backslash is literal",
			[]seed{doc(`C:\scans`), doc("scans")},
			docsbot.SearchQuery{Text: `\`},
			[]string{`C:\scans`},
		},
		{
			"emoji query is a literal substring",
			[]seed{doc("Чек 🧾 магазин"), doc("Чек магазин")},
			docsbot.SearchQuery{Text: "🧾"},
			[]string{"Чек 🧾 магазин"},
		},
		{
			"upper-case Cyrillic query matches a lower-case title",
			[]seed{doc("договор аренды")},
			docsbot.SearchQuery{Text: "ДОГОВОР"},
			[]string{"договор аренды"},
		},
		{
			"HTML in a query is plain text",
			[]seed{doc("<b>счёт</b>"), doc("счёт")},
			docsbot.SearchQuery{Text: "<b>"},
			[]string{"<b>счёт</b>"},
		},
		{
			"offset past the end is empty",
			[]seed{doc("Чек 1"), doc("Чек 2")},
			docsbot.SearchQuery{Text: "чек", Offset: 5},
			nil,
		},
		{
			"Inbox is found by its label",
			[]seed{{title: "scan", cat: docsbot.CatInbox}, doc("other")},
			docsbot.SearchQuery{Text: "входящ", Cats: []docsbot.Category{docsbot.CatInbox}, Fuzzy: true},
			[]string{"scan"},
		},
		{
			"«Другое» also finds a retired slug, at the category rank",
			[]seed{doc("Другой договор"), {title: "Старый договор", cat: "contracts"}, doc("scan"), {title: "Полис", cat: docsbot.CatAuto}},
			docsbot.SearchQuery{Text: "друг", Cats: []docsbot.Category{docsbot.CatOther}},
			[]string{"Другой договор", "scan", "Старый договор"},
		},
		{
			"a retired slug is not found by another category",
			[]seed{{title: "scan", cat: "contracts"}, {title: "Паспорт РК", cat: docsbot.CatPassport}},
			docsbot.SearchQuery{Text: "паспорт", Cats: []docsbot.Category{docsbot.CatPassport}},
			[]string{"Паспорт РК"},
		},
		{
			"pending and another user's documents are not found",
			[]seed{{title: "Паспорт", pending: true}, {title: "Паспорт РК", cat: docsbot.CatPassport, foreign: true}},
			docsbot.SearchQuery{Text: "паспорт", Cats: []docsbot.Category{docsbot.CatPassport}, Fuzzy: true},
			nil,
		},
	}
	repo, pool := inlineEnv(t)
	ctx := t.Context()
	for i, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			u := docsbot.UserID(makeUser(t, repo, int64(1000+2*i)).ID.String())
			other := docsbot.UserID(makeUser(t, repo, int64(1001+2*i)).ID.String())
			for j, s := range tt.seed {
				age := time.Duration(len(tt.seed)-j) * time.Minute
				switch {
				case s.pending:
					_, err := createDoc(ctx, repo, docsbot.IncomingFile{
						UserID: u, Kind: docsbot.KindDocument, Title: s.title, FileID: "p-" + s.title, FileUniqueID: "p-" + s.title,
					})
					require.NoError(t, err)
				case s.foreign:
					savedAt(t, repo, pool, other, s.title, s.cat, age)
				default:
					savedAt(t, repo, pool, u, s.title, s.cat, age)
				}
			}
			q := tt.q
			q.Limit = 10

			got, err := repo.Search(ctx, u, q)

			require.NoError(t, err)
			if tt.want == nil {
				require.Empty(t, got)
				return
			}
			require.Equal(t, tt.want, titles(got))
		})
	}
}
