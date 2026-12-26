package telegram

import (
	"fmt"
	"html"
	"strconv"

	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/platform/emoji"
)

// renderCatalog (HTML) lists «Входящие» and the categories with counts, then the
// upcoming expiries when there are any; nil keyboard means an empty list.
func renderCatalog(c docsbot.Catalog) (string, *models.InlineKeyboardMarkup) {
	total := c.Total()
	if total == 0 {
		return emoji.Folder.Tag() + " " + textCatalogEmpty, nil
	}
	var rows [][]models.InlineKeyboardButton
	if c.Inbox > 0 {
		rows = append(rows, []models.InlineKeyboardButton{
			emoji.Inbox.On(countButton(docsbot.CatInbox.Label(), c.Inbox, categoryCB(docsbot.CatInbox, 1))),
		})
	}
	categories := make([]models.InlineKeyboardButton, len(c.Counts))
	for i, cc := range c.Counts {
		categories[i] = countButton(cc.Category.Label(), cc.Count, categoryCB(cc.Category, 1))
	}
	rows = append(rows, pairRows(categories)...)
	if c.Expiries > 0 {
		rows = append(rows, []models.InlineKeyboardButton{
			emoji.Cal.On(countButton(textUpcoming, c.Expiries, docCB(actUpcoming, ""))),
		})
	}
	text := emoji.Folder.Tag() + " " + fmt.Sprintf(textCatalogTitle, total) + "\n" + emoji.Search.Tag() + " " + textCatalogSearch
	return text, &models.InlineKeyboardMarkup{InlineKeyboard: rows}
}

// countButton opens a part of the catalog that holds n documents.
func countButton(label string, n int, data string) models.InlineKeyboardButton {
	return models.InlineKeyboardButton{Text: fmt.Sprintf(textCatalogCount, label, n), CallbackData: data}
}

// categoryCB opens a page of a category.
func categoryCB(cat docsbot.Category, page int) string {
	return docCB(actListCat, "", string(cat), strconv.Itoa(page))
}

// toCatalogRow leads from a list back to the catalog.
func toCatalogRow() []models.InlineKeyboardButton {
	return []models.InlineKeyboardButton{{Text: btnBackToCats, CallbackData: docCB(actListBack, "")}}
}

// documentRows are the documents of a list, a button each that opens the card.
// from is the page they are on, for the way back (see backFromOrig).
func documentRows(docs []docsbot.Document, from ...string) [][]models.InlineKeyboardButton {
	rows := make([][]models.InlineKeyboardButton, len(docs))
	for i, label := range documentLabels(docs) {
		btn := models.InlineKeyboardButton{Text: label, CallbackData: docCB(actOpenCard, docs[i].ID, from...)}
		if needsUser(docs[i]) {
			btn = emoji.Warn.On(btn)
		}
		rows[i] = []models.InlineKeyboardButton{btn}
	}
	return rows
}

// renderCategoryPage lists one page of a category (HTML). It may have no
// documents: the last one was moved or deleted since the button was drawn.
func renderCategoryPage(p docsbot.CategoryPage) (string, *models.InlineKeyboardMarkup) {
	label := html.EscapeString(p.Category.Label())
	text := fmt.Sprintf(textCategoryTitle, label, p.Total) + "\n" + textCategoryOrder
	if len(p.Docs) == 0 {
		text = fmt.Sprintf(textCategoryEmpty, label)
	}
	rows := documentRows(p.Docs, "l", string(p.Category), strconv.Itoa(p.Page))
	if nav := paginationRow(p); nav != nil {
		rows = append(rows, nav)
	}
	if folder, ok := folderButton(p.Chosen, p.FolderID); ok {
		rows = append(rows, []models.InlineKeyboardButton{folder})
	}
	rows = append(rows, toCatalogRow())
	return categoryIcon(p.Category).Tag() + " " + text, &models.InlineKeyboardMarkup{InlineKeyboard: rows}
}

// paginationRow shows ◀ page/pages ▶; arrows appear only where there is a page.
func paginationRow(p docsbot.CategoryPage) []models.InlineKeyboardButton {
	if p.Pages <= 1 {
		return nil
	}
	var prev, next string
	if p.Page > 1 {
		prev = categoryCB(p.Category, p.Page-1)
	}
	if p.Page < p.Pages {
		next = categoryCB(p.Category, p.Page+1)
	}
	return pagerRow(fmt.Sprintf("%d/%d", p.Page, p.Pages), prev, next)
}

// pagerRow is ◀ label ▶ of a paged list; an arrow appears only with its data.
func pagerRow(label, prev, next string) []models.InlineKeyboardButton {
	var row []models.InlineKeyboardButton
	if prev != "" {
		row = append(row, models.InlineKeyboardButton{Text: "◀", CallbackData: prev})
	}
	row = append(row, models.InlineKeyboardButton{Text: label, CallbackData: docCB(actNoop, "")})
	if next != "" {
		row = append(row, models.InlineKeyboardButton{Text: "▶", CallbackData: next})
	}
	return row
}

// shownQueryRunes is how much of a query is repeated when nothing was found.
const shownQueryRunes = 60

// renderFound lists one page of search results (HTML); nil keyboard means the
// query was blank. The pages re-run the remembered query (searchCB), and a card
// opened from a page returns to it.
func renderFound(f docsbot.Found) (string, *models.InlineKeyboardMarkup) {
	if f.BlankQuery {
		return textSearchHint, nil
	}
	text := foundTitle(f)
	if len(f.Docs) == 0 {
		text = fmt.Sprintf(textNothingFound, html.EscapeString(truncate(f.Query, shownQueryRunes)))
	}
	page := strconv.Itoa(f.Page)
	rows := documentRows(f.Docs, "s", page)
	if f.Page > 1 || f.More {
		var prev, next string
		if f.Page > 1 {
			prev = searchCB(f.Page - 1)
		}
		if f.More {
			next = searchCB(f.Page + 1)
		}
		rows = append(rows, pagerRow(page, prev, next))
	}
	rows = append(rows, toCatalogRow())
	return emoji.Search.Tag() + " " + text, &models.InlineKeyboardMarkup{InlineKeyboard: rows}
}

// foundTitle heads a search page: the exact count when it is known (a single
// page, or the last one), otherwise how many are shown and that more exist.
func foundTitle(f docsbot.Found) string {
	from, to := f.From(), f.From()+len(f.Docs)-1
	switch {
	case f.More:
		return fmt.Sprintf(textFoundMore, to, from, to)
	case f.Page > 1:
		return fmt.Sprintf(textFoundRange, to, plural(to, pluralDocumentOne, pluralDocumentFew, pluralDocumentMany), from, to)
	}
	return fmt.Sprintf(textFoundTitle, to, plural(to, pluralDocumentOne, pluralDocumentFew, pluralDocumentMany))
}
