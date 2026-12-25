package telegram

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/alexe0110/most-app/internal/docsbot"
)

// listTitleRunes is how many runes of a title a list button or a status line
// shows; on a list button what tells equal titles apart is among them.
const listTitleRunes = 30

// listRow is what the button of a document says in a list.
type listRow struct {
	lead  string // goes before the title, never shortened
	title string
	// facts can tell rows with one title apart, the plainest first; an unknown
	// one is "". Every row of a page has the same facts in the same order.
	facts []string
}

// label is the row in at most limit runes. Only the title gives way: a
// shortened fact would tell nothing.
func (r listRow) label(fact string, limit int) string {
	if fact != "" {
		fact = " · " + fact
	}
	room := limit - utf8.RuneCountInString(r.lead) - utf8.RuneCountInString(fact)
	return r.lead + truncateMiddle(r.title, room) + fact
}

// listLabels are the buttons' texts of one page, no two of which read the same.
// Rows whose shown titles are equal get the first fact that tells all of them
// apart, or a number when none does.
func listLabels(rows []listRow, limit int) []string {
	labels := make([]string, len(rows))
	for i, r := range rows {
		labels[i] = r.label("", limit)
	}
	for _, same := range alike(labels) {
		fact := tellingFact(rows, same)
		if fact < 0 {
			continue
		}
		for _, i := range same {
			labels[i] = rows[i].label(rows[i].facts[fact], limit)
		}
	}
	// What still reads the same gets a number. No number is given twice, so two
	// numbered rows always differ and every turn numbers at least one more.
	number := 0
	for groups := alike(labels); len(groups) > 0; groups = alike(labels) {
		for _, same := range groups {
			for _, i := range same {
				number++
				labels[i] = rows[i].label(fmt.Sprintf(textRowNumber, number), limit)
			}
		}
	}
	return labels
}

// alike groups the indexes of labels that read the same, letter case aside; a
// label unlike any other is in no group.
func alike(labels []string) [][]int {
	byText := make(map[string][]int, len(labels))
	for i, l := range labels {
		byText[strings.ToLower(l)] = append(byText[strings.ToLower(l)], i)
	}
	var groups [][]int
	for i, l := range labels { // in the order of the page
		if same := byText[strings.ToLower(l)]; len(same) > 1 && same[0] == i {
			groups = append(groups, same)
		}
	}
	return groups
}

// tellingFact is the first fact known for all of these rows and different in
// each, -1 when there is none.
func tellingFact(rows []listRow, same []int) int {
	for fact := range rows[same[0]].facts {
		values := make(map[string]bool, len(same))
		for _, i := range same {
			if v := rows[i].facts[fact]; v != "" {
				values[v] = true
			}
		}
		if len(values) == len(same) {
			return fact
		}
	}
	return -1
}

// documentLabels are listLabels of documents: equal titles differ by file type,
// else by the day the document was saved, else by both.
func documentLabels(docs []docsbot.Document) []string {
	rows := make([]listRow, len(docs))
	for i, doc := range docs {
		kind, saved := fileType(doc), formatDate(doc.CreatedAt)
		both := saved
		if kind != "" {
			both = kind + " · " + saved
		}
		rows[i] = listRow{title: doc.Title, facts: []string{kind, saved, both}}
	}
	return listLabels(rows, listTitleRunes)
}
