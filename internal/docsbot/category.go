package docsbot

// Category is a document bucket. The stored value is a stable slug; the Russian
// label (also the Drive folder name) comes from the categories table below.
type Category string

// Categories (docs/products/most-files.md).
const (
	CatPassport     Category = "passport"
	CatCertificates Category = "certificates"
	CatInsurance    Category = "insurance"
	CatRealty       Category = "realty"
	CatReceipts     Category = "receipts"
	CatAuto         Category = "auto"
	CatMedical      Category = "medical"
	CatTravel       Category = "travel"
	CatEducation    Category = "education"
	CatWork         Category = "work"
	CatOther        Category = "other"
	// CatInbox holds the documents the user saved without sorting them. It is a
	// registered slug with its own label and cloud folder, but not a regular
	// category: pickers offer it separately, and «Другое» never absorbs it.
	CatInbox Category = "inbox"
)

// categories is the single source of truth: slug, display label and Drive folder
// name, in display order: Inbox first, then the regular categories with CatOther
// last.
var categories = []struct {
	slug    Category
	label   string
	regular bool // offered in the category pickers and counted by Catalog.Counts
}{
	{CatInbox, "Входящие", false},
	{CatPassport, "Паспорт и ID", true},
	{CatCertificates, "Справки", true},
	{CatInsurance, "Страховки", true},
	{CatRealty, "Недвижимость", true},
	{CatReceipts, "Чеки и гарантии", true},
	{CatAuto, "Авто", true},
	{CatMedical, "Медицина", true},
	{CatTravel, "Путешествия", true},
	{CatEducation, "Учёба", true},
	{CatWork, "Работа", true},
	{CatOther, "Другое", true},
}

// AllCategories lists the regular categories in display order
// (docs/products/most-files.md); CatInbox is not among them.
var AllCategories = func() []Category {
	var out []Category
	for _, c := range categories {
		if c.regular {
			out = append(out, c.slug)
		}
	}
	return out
}()

// KnownCategories lists every registered slug in display order: CatInbox, then
// AllCategories. A stored slug outside it reads as CatOther.
func KnownCategories() []Category {
	out := make([]Category, len(categories))
	for i, c := range categories {
		out[i] = c.slug
	}
	return out
}

// Valid reports whether c is one of KnownCategories.
func (c Category) Valid() bool {
	for _, k := range categories {
		if c == k.slug {
			return true
		}
	}
	return false
}

// Label is the Russian display name. An unknown or retired slug reads «Другое».
func (c Category) Label() string {
	for _, k := range categories {
		if c == k.slug {
			return k.label
		}
	}
	return CatOther.Label()
}

// FolderName is the Drive folder name of the category; it equals the label.
func (c Category) FolderName() string { return c.Label() }

// ParseCategory turns a stored or callback string into a Category.
func ParseCategory(s string) (Category, bool) {
	c := Category(s)
	return c, c.Valid()
}

// foldCategoryCounts merges counts of unknown (retired) slugs into CatOther and
// orders the result by KnownCategories, so CatInbox keeps its own count;
// categories without documents are omitted.
func foldCategoryCounts(counts []CategoryCount) []CategoryCount {
	byCat := make(map[Category]int, len(categories))
	for _, cc := range counts {
		c := cc.Category
		if !c.Valid() {
			c = CatOther
		}
		byCat[c] += cc.Count
	}
	var out []CategoryCount
	for _, c := range KnownCategories() {
		if n := byCat[c]; n > 0 {
			out = append(out, CategoryCount{Category: c, Count: n})
		}
	}
	return out
}
