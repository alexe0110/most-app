package telegram_test

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/go-telegram/bot"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/docsbottest"
	"github.com/alexe0110/most-app/internal/docsbot/telegram"
	"github.com/alexe0110/most-app/internal/platform/tg"
)

const (
	updatingLine = "☁️ Обновляю на Google Диске…"
	inCloudLine  = "☁️ Telegram · Google Диск"
)

// syncEnv is the bot and the worker's Notifier over one repository, one Bot API
// and, unless the process restarted, one memory.
type syncEnv struct {
	b    *bot.Bot
	n    *telegram.Notifier
	api  *fakeBotAPI
	repo *docsbottest.FakeRepo
	ctx  context.Context
	id   docsbot.DocumentID
}

// newSyncEnv has one document with a copy on Google Drive. restarted gives the
// Notifier a memory of its own.
func newSyncEnv(t *testing.T, restarted bool) *syncEnv {
	t.Helper()
	log, cloud := slog.New(slog.DiscardHandler), docsbottest.FakeStorage{IsConnected: true, ExistsRes: true}
	origins, renames, cards := telegram.NewOrigins(), telegram.NewRenames(), telegram.NewUpdatingCards()
	b, _, repo := newBotOpts(t, log, cloud, telegram.WithOrigins(origins), telegram.WithRenames(renames), telegram.WithUpdatingCards(cards))
	if restarted {
		cards = telegram.NewUpdatingCards()
	}
	e := newNotifierEnv(t) // its API gets the calls of the handlers too
	svc := docsbottest.NewCloudsService(repo, docsbottest.Google(cloud), docsbottest.Ports{Folders: repo, Status: repo.Status, Reminders: repo.Reminders})
	n := telegram.NewNotifier(e.bot, telegram.NotifierDeps{
		Users: chatLookup{}, Auth: docsbottest.FakeAuth{}, Service: svc, History: repo.Status, Log: log,
	}, telegram.WithNotifierOrigins(origins), telegram.WithNotifierRenames(renames), telegram.WithNotifierUpdatingCards(cards))
	doc := repo.Seed(docsbot.Document{
		UserID: docsbottest.TestUserID, Status: docsbot.StatusSaved, Category: docsbot.CatOther, Title: "Полис",
		BackupStatus: docsbot.BackupBackedUp, RemoteID: "f1", SyncStatus: docsbot.SyncOK,
	})
	return &syncEnv{b: b, n: n, api: e.api, repo: repo, ctx: tg.ContextWithUserID(t.Context(), docsbottest.TestUserID), id: doc.ID}
}

// press taps a button on message 7: data followed by the document's id and rest.
func (e *syncEnv) press(data, rest string) {
	e.b.ProcessUpdate(e.ctx, dataCallback(data+string(e.id)+rest))
}

// synced is the end of a sync: the worker stores the outcome, then tells it.
func (e *syncEnv) synced(t *testing.T, outcome docsbot.SyncStatus) {
	t.Helper()
	doc := e.repo.Docs[e.id]
	doc.SyncStatus = outcome
	e.repo.Docs[e.id] = doc
	require.NoError(t, e.n.SyncDone(e.ctx, docsbottest.TestUserID, e.id))
}

func (e *syncEnv) lastEdit() botCall {
	edits := e.api.callsOf("editMessageText")
	call := edits[len(edits)-1]
	call.text = telegram.Glyphs(call.text)
	return call
}

// After a change the card says that the copy is being updated, and the same
// message says where the document is once it is, however fast the worker is.
func TestCard_showsTheEndOfTheUpdate(t *testing.T) {
	actions := []struct {
		name    string
		prepare func(e *syncEnv)
		act     func(e *syncEnv)
		card    string // title and category after it
	}{
		{"category", func(*syncEnv) {}, func(e *syncEnv) { e.press("d:sc:", ":auto") }, "🚗 <b>Полис</b>\nАвто"},
		{"title", func(e *syncEnv) { e.press("d:rn:", "") }, func(e *syncEnv) {
			e.b.ProcessUpdate(e.ctx, textUpdateID(9, "Страховка"))
		}, "📁 <b>Страховка</b>\nДругое"},
		{"repeated update", func(e *syncEnv) {
			doc := e.repo.Docs[e.id]
			doc.SyncStatus = docsbot.SyncFailed
			e.repo.Docs[e.id] = doc
		}, func(e *syncEnv) { e.press("d:rs:", "") }, "📁 <b>Полис</b>\nДругое"},
	}
	for _, tt := range actions {
		for name, fast := range map[string]bool{"slow worker": false, "fast worker": true} {
			t.Run(tt.name+"/"+name, func(t *testing.T) {
				e := newSyncEnv(t, false)
				e.press("d:oc:", ":l:other:1")
				tt.prepare(e)
				if fast {
					e.api.beforeEdit = func() { e.synced(t, docsbot.SyncOK) }
				}

				tt.act(e)
				if !fast {
					require.Equal(t, tt.card+"\n\n"+updatingLine, e.lastEdit().text)
					e.synced(t, docsbot.SyncOK)
				}

				card := e.lastEdit()
				require.Equal(t, "7", card.messageID)
				require.Equal(t, tt.card+"\n\n"+inCloudLine, card.text)
				require.Contains(t, card.markup, telegram.BtnToList, "the way back stays")
				require.Empty(t, e.api.callsOf("sendMessage"), "nothing new is sent")
			})
		}
	}
}

// The end of an update redraws only a card that still says it is being made.
func TestCard_updateEndsElsewhere(t *testing.T) {
	const more = "Сохранён"
	tests := []struct {
		name    string
		mod     func(t *testing.T, e *syncEnv) // after the category change, before the sync ends
		outcome docsbot.SyncStatus
		want    string // in the message, which the end of the sync leaves alone
	}{
		{"the user opened «Ещё»", func(_ *testing.T, e *syncEnv) { e.press("d:m:", "") }, docsbot.SyncOK, more},
		{"the user went to the list", func(_ *testing.T, e *syncEnv) {
			e.b.ProcessUpdate(e.ctx, dataCallback("d:lc:auto:1"))
		}, docsbot.SyncOK, "<b>Авто · 1</b>"},
		{"the user is typing a title", func(_ *testing.T, e *syncEnv) { e.press("d:rn:", "") }, docsbot.SyncOK, "Пришли новое название"},
		{"the document is gone", func(_ *testing.T, e *syncEnv) { e.press("d:dy:", "") }, docsbot.SyncOK, "Документ удалён"},
		{"the user is asked to confirm a deletion", func(_ *testing.T, e *syncEnv) { e.press("d:del:", "") }, docsbot.SyncOK, "Удалить"},
		{"the document was deleted from another message", func(t *testing.T, e *syncEnv) {
			e.b.ProcessUpdate(e.ctx, dataCallbackMsg(8, "d:dy:"+string(e.id)))
			require.NotContains(t, e.repo.Docs, e.id)
		}, docsbot.SyncOK, "Документ удалён"},
		{"the card of another document took the message", func(_ *testing.T, e *syncEnv) {
			other := e.repo.Seed(docsbot.Document{
				UserID: docsbottest.TestUserID, Status: docsbot.StatusSaved, Category: docsbot.CatOther, Title: "Скан",
				BackupStatus: docsbot.BackupBackedUp, RemoteID: "f2", SyncStatus: docsbot.SyncPending,
			})
			e.b.ProcessUpdate(e.ctx, dataCallback("d:cb:"+string(other.ID)))
		}, docsbot.SyncOK, "<b>Скан</b>"},
		{"the file is gone: a notice tells", func(*testing.T, *syncEnv) {}, docsbot.SyncMissing, updatingLine},
		{"changed again: the next sync tells", func(*testing.T, *syncEnv) {}, docsbot.SyncPending, updatingLine},
		{"failed: a notice tells", func(*testing.T, *syncEnv) {}, docsbot.SyncFailed, updatingLine},
		{"a batch status took the message", func(t *testing.T, e *syncEnv) {
			sm, err := e.repo.Status.Create(e.ctx, docsbottest.TestUserID, 100, 7, docsbot.StatusBatch)
			require.NoError(t, err)
			var last docsbot.Document
			for range 2 {
				last = e.repo.Seed(docsbot.Document{
					UserID: docsbottest.TestUserID, Status: docsbot.StatusSaved, Category: docsbot.CatOther, Title: "Скан",
					BackupStatus: docsbot.BackupBackedUp, RemoteID: "f2", SyncStatus: docsbot.SyncOK, StatusMessageID: sm.ID,
				})
			}
			require.NoError(t, e.n.UploadOutcome(e.ctx, docsbottest.TestUserID, last.ID))
		}, docsbot.SyncOK, "Загрузил 2 документа"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newSyncEnv(t, false)
			e.press("d:sc:", ":auto")
			tt.mod(t, e)
			edits := len(e.api.callsOf("editMessageText"))
			if _, exists := e.repo.Docs[e.id]; exists {
				e.synced(t, tt.outcome)
			} else {
				require.NoError(t, e.n.SyncDone(e.ctx, docsbottest.TestUserID, e.id))
			}

			require.Len(t, e.api.callsOf("editMessageText"), edits)
			require.Contains(t, e.lastEdit().text, tt.want)
			require.Empty(t, e.api.callsOf("sendMessage"))
		})
	}
}

// A press that leaves the card as it is does not end its wait.
func TestCard_updateEndsAfterAPressThatLeavesTheCard(t *testing.T) {
	tests := []struct {
		name  string
		press func(e *syncEnv)
	}{
		{"the file is sent", func(e *syncEnv) { e.press("d:snd:", "") }},
		{"a category that is no more", func(e *syncEnv) { e.press("d:sc:", ":retired") }},
		{"a category that is no target", func(e *syncEnv) { e.press("d:sc:", ":inbox") }},
		{"nothing to repeat", func(e *syncEnv) { e.press("d:rs:", "") }},
		{"a button that does nothing", func(e *syncEnv) { e.b.ProcessUpdate(e.ctx, dataCallback("d:noop")) }},
		{"a failure", func(e *syncEnv) {
			e.repo.ChosenErr = errors.New("db down")
			e.press("d:sc:", ":work")
			e.repo.ChosenErr = nil
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newSyncEnv(t, false)
			e.press("d:sc:", ":auto")
			tt.press(e)
			require.Len(t, e.api.callsOf("editMessageText"), 1, "the card is as it was")

			e.synced(t, docsbot.SyncOK)

			require.Equal(t, "🚗 <b>Полис</b>\nАвто\n\n"+inCloudLine, e.lastEdit().text)
		})
	}
}

// Once another screen is on its way to the message, the end of the update is not
// drawn: it could come second and cover the screen.
func TestCard_updateEndsWhileAnotherScreenOpens(t *testing.T) {
	for name, press := range map[string]string{"«Ещё»": "d:m:", "a new title": "d:rn:", "a deletion": "d:del:"} {
		t.Run(name, func(t *testing.T) {
			e := newSyncEnv(t, false)
			e.press("d:sc:", ":auto")
			e.api.beforeEdit = func() { e.synced(t, docsbot.SyncOK) }

			e.press(press, "")

			require.Len(t, e.api.callsOf("editMessageText"), 2, "the card and the screen")
		})
	}
}

// A press during the redraw may come to Telegram first: the redraw then covers
// the prompt, and a text typed after it is a search, not the new title.
func TestCard_redrawOverAPromptEndsIt(t *testing.T) {
	prompt := func(e *syncEnv) func() { return func() { e.press("d:rn:", "") } }
	tests := []struct {
		name   string
		redraw func(t *testing.T, e *syncEnv)
	}{
		{"by the worker", func(t *testing.T, e *syncEnv) {
			e.press("d:sc:", ":auto")
			e.api.beforeEdit = prompt(e)
			e.synced(t, docsbot.SyncOK)
		}},
		{"by the handler, when the update ended while it drew the card", func(_ *testing.T, e *syncEnv) {
			e.api.beforeEdit = func() {
				doc := e.repo.Docs[e.id]
				doc.SyncStatus = docsbot.SyncOK
				e.repo.Docs[e.id] = doc
				e.api.beforeEdit = prompt(e)
			}
			e.press("d:sc:", ":auto")
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newSyncEnv(t, false)
			tt.redraw(t, e)
			require.Contains(t, e.lastEdit().text, inCloudLine)

			e.b.ProcessUpdate(e.ctx, textUpdateID(9, "полис"))

			require.Contains(t, e.lastEdit().text, inCloudLine)
			require.Equal(t, "Полис", e.repo.Docs[e.id].Title)
		})
	}
}

// A document renamed while it was being uploaded is uploaded under the old name
// and updated after that: its status message shows the end of both.
func TestUploadOutcome_statusShowsTheEndOfTheUpdate(t *testing.T) {
	for name, fast := range map[string]bool{"slow worker": false, "fast worker": true} {
		t.Run(name, func(t *testing.T) {
			e := newSyncEnv(t, false)
			sm, err := e.repo.Status.Create(e.ctx, docsbottest.TestUserID, 100, 70, docsbot.StatusSingle)
			require.NoError(t, err)
			doc := e.repo.Docs[e.id]
			doc.SyncStatus, doc.StatusMessageID = docsbot.SyncPending, sm.ID
			e.repo.Docs[e.id] = doc
			if fast {
				e.api.beforeEdit = func() { e.synced(t, docsbot.SyncOK) }
			}

			require.NoError(t, e.n.UploadOutcome(e.ctx, docsbottest.TestUserID, e.id))
			if !fast {
				require.Contains(t, e.lastEdit().text, updatingLine)
				e.synced(t, docsbot.SyncOK)
			}

			require.Equal(t, "70", e.lastEdit().messageID)
			require.Contains(t, e.lastEdit().text, inCloudLine)
		})
	}
}

// The status message was deleted and sent again: the new one shows the end.
func TestUploadOutcome_resentStatusShowsTheEndOfTheUpdate(t *testing.T) {
	e := newSyncEnv(t, false)
	sm, err := e.repo.Status.Create(e.ctx, docsbottest.TestUserID, 100, 70, docsbot.StatusSingle)
	require.NoError(t, err)
	doc := e.repo.Docs[e.id]
	doc.SyncStatus, doc.StatusMessageID = docsbot.SyncPending, sm.ID
	e.repo.Docs[e.id] = doc
	e.api.editErr = "Bad Request: message to edit not found"
	require.NoError(t, e.n.UploadOutcome(e.ctx, docsbottest.TestUserID, e.id))
	e.api.editErr = ""

	e.synced(t, docsbot.SyncOK)

	require.Equal(t, "500", e.lastEdit().messageID)
	require.Contains(t, e.lastEdit().text, inCloudLine)
	require.Len(t, e.api.callsOf("sendMessage"), 1, "only the status itself")
}

// A failed edit is an error to log, except for a message or a chat that is gone.
func TestNotifier_SyncDone_editFails(t *testing.T) {
	tests := []struct {
		name    string
		desc    string
		code    int
		wantErr bool
	}{
		{"message deleted", "Bad Request: message to edit not found", 400, false},
		{"bot blocked", "Forbidden: bot was blocked by the user", 403, false},
		{"already drawn", "Bad Request: message is not modified", 400, false},
		{"Telegram is down", "Internal Server Error", 500, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newSyncEnv(t, false)
			e.press("d:sc:", ":auto")
			doc := e.repo.Docs[e.id]
			doc.SyncStatus = docsbot.SyncOK
			e.repo.Docs[e.id] = doc
			e.api.editErr, e.api.editCode = tt.desc, tt.code

			err := e.n.SyncDone(e.ctx, docsbottest.TestUserID, e.id)

			require.Equal(t, tt.wantErr, err != nil, "%v", err)
			require.Empty(t, e.api.callsOf("sendMessage"))
		})
	}
}

// Of a card open in two messages only the one that last said «Обновляю…» is
// redrawn, and once.
func TestCard_twoMessagesOfOneDocument(t *testing.T) {
	e := newSyncEnv(t, false)
	e.press("d:sc:", ":auto")
	e.b.ProcessUpdate(e.ctx, dataCallbackMsg(8, "d:oc:"+string(e.id)+":l:auto:1"))
	edits := len(e.api.callsOf("editMessageText"))

	e.synced(t, docsbot.SyncOK)

	require.Len(t, e.api.callsOf("editMessageText"), edits+1)
	require.Equal(t, "8", e.lastEdit().messageID)
	require.Contains(t, e.lastEdit().text, inCloudLine)
	require.Empty(t, e.api.callsOf("sendMessage"))
}

// A rename and a category change before the worker ran: the card ends with both.
func TestCard_twoChangesBeforeOneSync(t *testing.T) {
	e := newSyncEnv(t, false)
	e.press("d:rn:", "")
	e.b.ProcessUpdate(e.ctx, textUpdateID(9, "Страховка"))
	e.press("d:sc:", ":auto")

	e.synced(t, docsbot.SyncOK)

	require.Equal(t, "🚗 <b>Страховка</b>\nАвто\n\n"+inCloudLine, e.lastEdit().text)
}

// The second tap of «Повторить обновление» comes from a keyboard that is gone by
// then: it starts nothing and must not cost the card its end.
func TestCard_secondRetryTapKeepsTheWait(t *testing.T) {
	e := newSyncEnv(t, false)
	doc := e.repo.Docs[e.id]
	doc.SyncStatus = docsbot.SyncFailed
	e.repo.Docs[e.id] = doc
	e.press("d:rs:", "")
	e.press("d:rs:", "")

	e.synced(t, docsbot.SyncOK)

	require.Contains(t, e.lastEdit().text, inCloudLine)
}

// A picker left over from the earlier choice becomes the card; while the copy is
// being updated that card waits for the end like any other.
func TestCard_leftoverPickerWaitsForTheUpdate(t *testing.T) {
	e := newSyncEnv(t, false)
	doc := e.repo.Docs[e.id]
	doc.SyncStatus, doc.UpdatedAt = docsbot.SyncPending, time.Now().Add(-time.Hour)
	e.repo.Docs[e.id] = doc
	e.b.ProcessUpdate(e.ctx, onPicker(dataCallback("d:cat:"+string(e.id)+":auto")))
	require.Contains(t, e.lastEdit().text, updatingLine)

	e.synced(t, docsbot.SyncOK)

	require.Contains(t, e.lastEdit().text, inCloudLine)
}
