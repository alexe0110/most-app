package telegram

import (
	"strings"

	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/docsbot"
)

// renderInline turns an inline answer into Telegram results and, for the states
// that have nothing to show, the button above them that opens the bot. The file is sent
// as it is stored; titled puts the title, and nothing else, under a document, which the
// description tells beforehand. A photo never gets one.
func renderInline(res docsbot.InlineResult, titled bool) ([]models.InlineQueryResult, *models.InlineQueryResultsButton) {
	results := make([]models.InlineQueryResult, 0, len(res.Docs))
	for _, doc := range res.Docs {
		desc := inlineDescription(doc)
		if doc.Kind == docsbot.KindPhoto {
			results = append(results, &models.InlineQueryResultCachedPhoto{
				ID: string(doc.ID), PhotoFileID: doc.TgFileID, Title: doc.Title, Description: desc,
			})
			continue
		}
		caption := ""
		if titled {
			caption, desc = doc.Title, textInlineTitled+desc
		}
		results = append(results, &models.InlineQueryResultCachedDocument{
			ID: string(doc.ID), DocumentFileID: doc.TgFileID, Title: doc.Title, Description: desc, Caption: caption,
		})
	}
	var text string
	switch res.State {
	case docsbot.InlineUnknown:
		text = btnInlineUnknown
	case docsbot.InlineEmpty:
		text = btnInlineEmpty
	case docsbot.InlineDisabled:
		text = btnInlineDisabled
	default:
		return results, nil
	}
	return results, &models.InlineQueryResultsButton{Text: text, StartParameter: startInline}
}

// inlineDescription is the grey line under a result: «Category · type · size».
func inlineDescription(doc docsbot.Document) string {
	parts := []string{doc.Category.Label()}
	if t := fileType(doc); t != "" {
		parts = append(parts, t)
	}
	if sz := humanSize(doc.FileSize); sz != "" {
		parts = append(parts, sz)
	}
	return strings.Join(parts, " · ")
}

// truncateMiddle shortens s to n runes by cutting the middle, so both the start
// and the end (often a number or a year) stay visible: "Договор аренды…2026".
func truncateMiddle(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	tail := (n - 1) / 2
	head := n - 1 - tail
	return strings.TrimRight(string(r[:head]), " ") + "…" + strings.TrimLeft(string(r[len(r)-tail:]), " ")
}

// truncate shortens s to n runes, adding an ellipsis.
func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

// plural picks the Russian noun form for n: one (1, 21), few (2-4, 22-24) or
// many (0, 5-20, 25-30...).
func plural(n int, one, few, many string) string {
	if n < 0 {
		n = -n
	}
	switch {
	case n%100 >= 11 && n%100 <= 14:
		return many
	case n%10 == 1:
		return one
	case n%10 >= 2 && n%10 <= 4:
		return few
	default:
		return many
	}
}
