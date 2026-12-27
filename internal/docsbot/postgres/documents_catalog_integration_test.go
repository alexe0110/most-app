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
			"typo in one word of a longer title: shorter title first, below the literal match",
			[]seed{doc("Договр с опечаткой"), doc("Договор аренды квартиры"), doc("Договор займа"), doc("Полис")},
			docsbot.SearchQuery{Text: "договр", Fuzzy: true, FuzzyWord: true},
			[]string{"Договр с опечаткой", "Договор займа", "Договор аренды квартиры"},
		},
		{
			"typo and an extension in the title",
			[]seed{doc("Выписка.csv"), doc("Письмо из налоговой.p7s")},
			docsbot.SearchQuery{Text: "выпска", Fuzzy: true, FuzzyWord: true},
			[]string{"Выписка.csv"},
		},
		{
			"a short query does not match a part of a title by similarity",
			[]seed{doc("Договор аренды квартиры")},
			docsbot.SearchQuery{Text: "дог0", Fuzzy: true},
			nil,
		},
		{
			"«е» finds «ё», in every rank",
			[]seed{doc("Чек 1"), doc("Мой счёт"), doc("Счёт за свет"), doc("СЧЁТ")},
			docsbot.SearchQuery{Text: "счет", Fuzzy: true, FuzzyWord: true},
			[]string{"СЧЁТ", "Счёт за свет", "Мой счёт"},
		},
		{
			"«ё» finds «е», any case",
			[]seed{doc("Счет за интернет")},
			docsbot.SearchQuery{Text: "СЧЁТ"},
			[]string{"Счет за интернет"},
		},
		{
			"composed query, decomposed title",
			[]seed{doc("Трудово\u0438\u0306 договор"), doc("Сче\u0308т"), doc("Re\u0301sume\u0301")},
			docsbot.SearchQuery{Text: "трудовой"},
			[]string{"Трудово\u0438\u0306 договор"},
		},
		{
			"decomposed query, composed title",
			[]seed{doc("Résumé"), doc("Resume")},
			docsbot.SearchQuery{Text: "re\u0301sume\u0301"},
			[]string{"Résumé"},
		},
		{
			"decomposed «ё» on both sides is «е»",
			[]seed{doc("Сче\u0308т"), doc("счет")},
			docsbot.SearchQuery{Text: "СЧЕ\u0308Т"},
			[]string{"счет", "Сче\u0308т"},
		},
		{
			"decomposed «й» and capitals in the query, composed title",
			[]seed{doc("Трудовой договор"), doc("Трудовои договор")},
			docsbot.SearchQuery{Text: "ТРУДОВОИ\u0306"},
			[]string{"Трудовой договор"},
		},
		{
			"quotes are plain text",
			[]seed{doc(`ТОО "Ромашка" O'Brien`), doc("ТОО Ромашка")},
			docsbot.SearchQuery{Text: `"Ромашка" O'`},
			[]string{`ТОО "Ромашка" O'Brien`},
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

// The titles FuzzyWordThreshold is chosen on: a typo in one word finds a longer
// title, another word does not, unless it has as much in common as a typo leaves.
func TestSearch_typoInLongTitle(t *testing.T) {
	corpus := []string{
		"Договор аренды квартиры", "Договор купли-продажи автомобиля", "Дополнительное соглашение к договору займа",
		"Договорённость об отпуске", "Трудовой договор с ТОО", "Трудовая книжка, скан",
		"Паспорт Иванов Иван", "Паспорт РК Айгерим 2031", "Загранпаспорт мамы", "Удостоверение личности",
		"Водительское удостоверение", "Права категории B", "Правила страхования КАСКО", "Пропуск в офис",
		"Справка с места работы", "Справка из поликлиники о прививках", "Справочник телефонов школы", "Приправа к плову, чек",
		"Полис ОСАГО Toyota 2026", "Полис ДМС для ребёнка", "Заявление в полицию", "Положение о премиях",
		"Свидетельство о рождении сына", "Свидетельство о браке", "Квитанция за электричество ноябрь",
		"Квартира на Абая, план", "Счёт за интернет", "Счётчик воды, показания", "Чек на холодильник Samsung",
		"Гарантийный талон на ноутбук", "Гараж, документы", "Виза в Японию", "Визитка нотариуса",
		"Билеты Алматы — Астана", "Бюллетень с собрания", "Диплом бакалавра", "Аттестат за 11 класс",
		"Аттестация по охране труда", "Результаты анализов крови", "Анкета в детский сад", "Рецепт от терапевта",
		"Рецензия на диссертацию", "Страховка на путешествие, Турция", "Расписка о займе", "Расписание занятий",
		"Выписка из банка.csv", "Письмо из налоговой.p7s",
	}
	tests := []struct {
		name  string
		found bool
		pairs [][2]string // query, title
	}{
		{"typo", true, [][2]string{
			{"договр", "Договор аренды квартиры"}, {"договр", "Дополнительное соглашение к договору займа"},
			{"догвор", "Договор аренды квартиры"}, {"догавор", "Договор аренды квартиры"}, {"доровор", "Договор аренды квартиры"},
			{"паспрот", "Паспорт Иванов Иван"}, {"пасспорт", "Паспорт Иванов Иван"}, {"паспорь", "Паспорт Иванов Иван"},
			{"поспорт", "Паспорт РК Айгерим 2031"}, {"пспорт", "Паспорт РК Айгерим 2031"}, {"загранпаспрт", "Загранпаспорт мамы"},
			{"спавка", "Справка с места работы"}, {"спарвка", "Справка с места работы"}, {"справкка", "Справка с места работы"},
			{"полс", "Полис ОСАГО Toyota 2026"}, {"плис", "Полис ДМС для ребёнка"},
			{"квитация", "Квитанция за электричество ноябрь"}, {"квитанцыя", "Квитанция за электричество ноябрь"},
			{"страхвка", "Страховка на путешествие, Турция"}, {"старховка", "Страховка на путешествие, Турция"},
			{"свидетелство", "Свидетельство о рождении сына"}, {"свидетельсво", "Свидетельство о рождении сына"},
			{"свидительство", "Свидетельство о браке"}, {"удостоверние", "Водительское удостоверение"},
			{"холодилник", "Чек на холодильник Samsung"}, {"гарнтийный", "Гарантийный талон на ноутбук"},
			{"ноутубк", "Гарантийный талон на ноутбук"}, {"дипом", "Диплом бакалавра"}, {"дипплом", "Диплом бакалавра"},
			{"аттистат", "Аттестат за 11 класс"}, {"атестат", "Аттестат за 11 класс"}, {"рецпт", "Рецепт от терапевта"},
			{"трудвая", "Трудовая книжка, скан"}, {"выпска", "Выписка из банка.csv"}, {"письо", "Письмо из налоговой.p7s"},
		}},
		{"another form of the word", true, [][2]string{
			{"аренда", "Договор аренды квартиры"}, {"анализы", "Результаты анализов крови"}, {"школа", "Справочник телефонов школы"},
		}},
		{"another word", false, [][2]string{
			{"выписка", "Расписка о займе"}, {"расписка", "Выписка из банка.csv"}, {"виза", "Визитка нотариуса"},
			{"полис", "Справка из поликлиники о прививках"}, {"полис", "Положение о премиях"},
			{"права", "Справка с места работы"}, {"справка", "Приправа к плову, чек"}, {"анализы", "Анкета в детский сад"},
			{"квартира", "Квитанция за электричество ноябрь"}, {"квитанция", "Квартира на Абая, план"},
			{"билет", "Бюллетень с собрания"}, {"билет", "Полис ДМС для ребёнка"}, {"паспорт", "Пропуск в офис"},
			{"паспорт", "Правила страхования КАСКО"}, {"паспрот", "Пропуск в офис"}, {"диплом", "Рецензия на диссертацию"},
			{"договр", "Трудовая книжка, скан"}, {"договр", "Полис ДМС для ребёнка"}, {"удостоверение", "Свидетельство о браке"},
			{"страховка", "Результаты анализов крови"}, {"чеки", "Счётчик воды, показания"}, {"счет", "Чек на холодильник Samsung"},
		}},
		{"another word that has as much in common as a typo", true, [][2]string{
			{"рецепт", "Рецензия на диссертацию"}, {"справка", "Справочник телефонов школы"}, {"гарантия", "Гараж, документы"},
			{"трудовой", "Аттестация по охране труда"}, {"загранпаспорт", "Паспорт Иванов Иван"},
			{"права", "Правила страхования КАСКО"}, {"полис", "Заявление в полицию"}, {"расписка", "Расписание занятий"},
			{"аттестат", "Аттестация по охране труда"},
		}},
		{"typo that leaves too little of the word", false, [][2]string{
			{"пиьсмо", "Письмо из налоговой.p7s"}, {"анлизы", "Результаты анализов крови"},
		}},
	}
	repo, pool := inlineEnv(t)
	u := docsbot.UserID(makeUser(t, repo, 960).ID.String())
	for i, title := range corpus {
		savedAt(t, repo, pool, u, title, docsbot.CatOther, time.Duration(i)*time.Minute)
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, p := range tt.pairs {
				require.Contains(t, corpus, p[1])
				got, err := repo.Search(t.Context(), u, docsbot.SearchQuery{Text: p[0], Fuzzy: true, FuzzyWord: true, Limit: len(corpus)})
				require.NoError(t, err)
				if tt.found {
					require.Contains(t, titles(got), p[1], "query %q", p[0])
				} else {
					require.NotContains(t, titles(got), p[1], "query %q", p[0])
				}
			}
		})
	}
}
