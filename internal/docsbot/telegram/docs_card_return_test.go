package telegram_test

import (
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/docsbottest"
	"github.com/alexe0110/most-app/internal/docsbot/telegram"
	"github.com/alexe0110/most-app/internal/platform/tg"
)

// listed are the documents a page has buttons for, as the buttons' data.
func listed(markup string) []string {
	return regexp.MustCompile(`d:oc:[^"]+`).FindAllString(markup, -1)
}

// Whatever is opened from a card and closed again, «К списку» leads to the very
// page the card was opened from.
func TestCard_keepsTheWayBack(t *testing.T) {
	pages := map[string]string{
		"second page of a category": "d:lc:" + string(docsbot.CatPassport) + ":2",
		"second page of a search":   "d:sb:2",
		"deadlines":                 "d:rmu",
	}
	// Presses on the card, with the document's id at the end or in place of "*"; a
	// text without "d:" is typed.
	detours := map[string][]string{
		"more":                      {"d:m:", "d:cb:"},
		"copy":                      {"d:m:", "d:cp:", "d:m:", "d:cp:", "d:cb:"},
		"copy from the card":        {"d:cp:*:c", "d:cb:"},
		"rename":                    {"d:m:", "d:rn:", "Паспорт новый"},
		"rename after a bad title":  {"d:m:", "d:rn:", " ", "Паспорт новый"},
		"rename, changed my mind":   {"d:m:", "d:rn:", "d:rnc:"},
		"category picker":           {"d:m:", "d:chc:", "d:cb:"},
		"reminder":                  {"d:m:", "d:rm:", "d:cb:"},
		"new date, changed my mind": {"d:m:", "d:rm:", "d:rmd:", "d:rnc:"},
		"delete, changed my mind":   {"d:m:", "d:del:", "d:dn:"},
	}
	for pageName, page := range pages {
		for detourName, detour := range detours {
			t.Run(pageName+"/"+detourName, func(t *testing.T) {
				b, sent, repo := newBot(t)
				ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
				expires := serviceToday().AddDate(1, 0, 0).Format("20060102")
				for i := range 12 {
					doc := seedPassport(repo, fmt.Sprintf("Паспорт %02d", i), fmt.Sprintf("u%d", i))
					yandexCopy(repo, doc.ID, docsbot.BackupReasonManual, "app:/Паспорт и ID/a.pdf")
					b.ProcessUpdate(ctx, dataCallbackMsg(sentMessageID, "d:rms:"+string(doc.ID)+":"+expires+":0"))
				}
				b.ProcessUpdate(ctx, textUpdate("паспорт")) // the search its pages belong to
				b.ProcessUpdate(ctx, dataCallbackMsg(sentMessageID, page))
				text, docs := last(sent.edits), listed(last(sent.editMarkups))
				require.NotEmpty(t, docs)
				id := strings.Split(docs[1], ":")[2]

				b.ProcessUpdate(ctx, dataCallbackMsg(sentMessageID, docs[1]))
				card := last(sent.editMarkups)
				for i, step := range detour {
					if strings.HasPrefix(step, "d:") {
						if !strings.Contains(step, "*") {
							step += "*"
						}
						b.ProcessUpdate(ctx, dataCallbackMsg(sentMessageID, strings.Replace(step, "*", id, 1)))
						continue
					}
					b.ProcessUpdate(ctx, textUpdateID(50+i, step))
				}

				require.Equal(t, card, last(sent.editMarkups), "the same card")
				require.Contains(t, card, `{"text":"`+telegram.BtnToList+`","callback_data":"`+page+`"}`)
				b.ProcessUpdate(ctx, dataCallbackMsg(sentMessageID, page))
				require.Equal(t, text, last(sent.edits))
				require.Equal(t, docs, listed(last(sent.editMarkups)), "the same page")
			})
		}
	}
}

// A card opened out of old search results leads back to them for as long as it has
// the button.
func TestCard_keepsAnOldSearch(t *testing.T) {
	tests := []struct {
		name  string
		steps []string // presses twenty minutes apart, "*" is the document
	}{
		{"opened late", []string{"d:oc:*:s:1"}},
		{"redrawn", []string{"d:oc:*:s:1", "d:cb:*", "d:cb:*"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			now := time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC)
			b, sent, repo := newBotOpts(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{}, telegram.WithWayBackClock(func() time.Time { return now }))
			ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
			doc := seedPassport(repo, "Паспорт", "u1")
			b.ProcessUpdate(ctx, textUpdate("паспорт"))
			results := last(sent.texts)
			for _, step := range tt.steps {
				now = now.Add(20 * time.Minute)
				b.ProcessUpdate(ctx, dataCallbackMsg(sentMessageID, strings.Replace(step, "*", string(doc.ID), 1)))
			}
			require.Contains(t, last(sent.editMarkups), telegram.BtnToList)

			now = now.Add(20 * time.Minute)
			b.ProcessUpdate(ctx, dataCallbackMsg(sentMessageID, "d:sb:1"))

			require.Equal(t, results, last(sent.edits))
		})
	}
}

// «Ещё» replaces the live status of a single upload for a while. The upload may
// end meanwhile; going back shows the status as it is by then.
func TestMore_onTheLiveStatus(t *testing.T) {
	tests := []struct {
		name    string
		outcome docsbot.BackupStatus // what the upload came to while «Ещё» was open
		want    string
		retry   bool
	}{
		{"still uploading", docsbot.BackupUploading, "☁️ Загружаю на Google Диск…", false},
		{"uploaded", docsbot.BackupBackedUp, "☁️ Telegram · Google Диск", false},
		{"failed", docsbot.BackupFailed, "⚠️ Не удалось загрузить на Google Диск. Документ в Telegram на месте.", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, sent, repo := newBotWith(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{IsConnected: true, ExistsRes: true})
			ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
			id := seedPending(repo, 1)[0]
			pick(ctx, b, id, 11)

			b.ProcessUpdate(ctx, dataCallbackMsg(11, "d:m:"+string(id)))
			require.Contains(t, last(sent.edits), "Сохранён")
			doc := repo.Docs[id]
			doc.BackupStatus = tt.outcome
			if tt.outcome == docsbot.BackupBackedUp {
				doc.BackupProvider, doc.BackupAccount, doc.RemoteID = docsbot.ProviderGoogle, docsbottest.AccountA, "F1"
			}
			repo.Docs[id] = doc
			b.ProcessUpdate(ctx, dataCallbackMsg(11, "d:cb:"+string(id)))

			require.Equal(t, "📁 <b>file0.pdf</b>\nДругое\n\n"+tt.want, telegram.Glyphs(last(sent.edits)))
			require.Equal(t, tt.retry, strings.Contains(last(sent.editMarkups), "d:rsm:"+string(doc.StatusMessageID)))

			// Elsewhere the same document is an ordinary card.
			b.ProcessUpdate(ctx, dataCallbackMsg(12, "d:cb:"+string(id)))
			require.NotContains(t, last(sent.editMarkups), "d:rsm:")
		})
	}
}
