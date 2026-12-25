package telegram_test

import (
	"cmp"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"testing"

	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/docsbottest"
	"github.com/alexe0110/most-app/internal/docsbot/telegram"
	"github.com/alexe0110/most-app/internal/platform/tg"
)

// A repeated upload leaves the document's card on the screen, with its actions
// and the way back to where it was opened from.
func TestRetry_keepsTheCard(t *testing.T) {
	const uploading = "📁 <b>Полис</b>\nДругое\n\n☁️ Загружаю на Google Диск…"
	tests := []struct {
		name string
		doc  docsbot.Document
		open bool // the card was opened from a list
		want []string
	}{
		{"failed upload, from its notice", docsbot.Document{BackupStatus: docsbot.BackupFailed, BackupReason: docsbot.BackupReasonQuota}, false,
			[]string{"📤 " + telegram.BtnCardSend, telegram.BtnCardMore}},
		{"lost file, from the card", docsbot.Document{BackupStatus: docsbot.BackupBackedUp, SyncStatus: docsbot.SyncMissing, RemoteID: "f1"}, true,
			[]string{"📤 " + telegram.BtnCardSend, telegram.BtnCardMore, telegram.BtnToList}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, sent, repo := newBotWith(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{IsConnected: true})
			ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
			tt.doc.UserID, tt.doc.Status, tt.doc.Category, tt.doc.Title = docsbottest.TestUserID, docsbot.StatusSaved, docsbot.CatOther, "Полис"
			doc := repo.Seed(tt.doc)
			if tt.open {
				b.ProcessUpdate(ctx, dataCallback("d:oc:"+string(doc.ID)+":l:other:1"))
				require.Contains(t, last(sent.editMarkups), "d:rt:"+string(doc.ID))
				sent.answers = nil
			}

			b.ProcessUpdate(ctx, dataCallback("d:rt:"+string(doc.ID)))

			require.Equal(t, docsbot.BackupPending, repo.Docs[doc.ID].BackupStatus)
			require.Equal(t, uploading, telegram.Glyphs(last(sent.edits)))
			require.Equal(t, tt.want, telegram.Labels(t, last(sent.editMarkups)))
			require.Equal(t, []string{""}, sent.answers, "no toast for a successful retry")

			edits := len(sent.edits)
			b.ProcessUpdate(ctx, dataCallback("d:rt:"+string(doc.ID)))
			require.Len(t, sent.edits, edits, "a second press changes nothing")
			require.Equal(t, telegram.ToastNotRetryable, last(sent.answers))
		})
	}
}

// The card a retry was pressed on is the status of the upload: the outcome
// redraws it, however fast the worker is, and nothing else is sent. A document of
// a finished batch comes from its card to that status too.
func TestRetry_outcomeRedrawsTheCard(t *testing.T) {
	failed := docsbot.Document{BackupStatus: docsbot.BackupFailed, BackupReason: docsbot.BackupReasonQuota}
	lost := docsbot.Document{BackupStatus: docsbot.BackupBackedUp, SyncStatus: docsbot.SyncMissing, RemoteID: "f1"}
	send, more, toList := "📤 "+telegram.BtnCardSend, telegram.BtnCardMore, telegram.BtnToList
	docs := []struct {
		name  string
		doc   docsbot.Document
		open  bool // the card was opened from a list
		batch bool // the document is in a finished batch
	}{
		{"failed upload, from its notice", failed, false, false},
		{"failed upload, from a list", failed, true, false},
		{"failed upload of a finished batch, from a list", failed, true, true},
		{"lost file, from a list", lost, true, false},
	}
	outcomes := []struct {
		name    string
		apply   func(*docsbot.Document)
		want    string
		buttons []string
	}{
		{"uploaded", func(d *docsbot.Document) {
			d.BackupStatus, d.BackupProvider, d.BackupAccount, d.RemoteID = docsbot.BackupBackedUp, docsbot.ProviderGoogle, docsbottest.AccountA, "f2"
		}, "☁️ Telegram · Google Диск", []string{send, "Google Диск", more}},
		{"failed", func(d *docsbot.Document) {
			d.BackupStatus, d.BackupReason = docsbot.BackupFailed, docsbot.BackupReasonUnavailable
		}, "⚠️ Не удалось загрузить на Google Диск. Документ в Telegram на месте.", []string{send, telegram.BtnRetryUpload, more}},
	}
	for _, tt := range docs {
		for _, outcome := range outcomes {
			for _, fast := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/%s/fast %t", tt.name, outcome.name, fast), func(t *testing.T) {
					cloud := docsbottest.FakeStorage{IsConnected: true}
					origins := telegram.NewOrigins()
					b, _, repo := newBotOpts(t, slog.New(slog.DiscardHandler), cloud, telegram.WithOrigins(origins))
					ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
					e := newNotifierEnv(t) // its API gets the calls of the handlers too
					svc := docsbottest.NewCloudsService(repo, docsbottest.Google(cloud), docsbottest.Ports{Folders: repo, Status: repo.Status, Reminders: repo.Reminders})
					n := telegram.NewNotifier(e.bot, telegram.NotifierDeps{
						Users: chatLookup{}, Auth: docsbottest.FakeAuth{}, Service: svc, History: repo.Status, Log: slog.New(slog.DiscardHandler),
					}, telegram.WithNotifierOrigins(origins))

					tt.doc.UserID, tt.doc.Status, tt.doc.Category, tt.doc.Title = docsbottest.TestUserID, docsbot.StatusSaved, docsbot.CatOther, "Полис"
					if tt.batch {
						sm, err := repo.Status.Create(ctx, docsbottest.TestUserID, 100, 3, docsbot.StatusBatch)
						require.NoError(t, err)
						require.NoError(t, repo.Status.Close(ctx, docsbottest.TestUserID, sm.ID))
						tt.doc.StatusMessageID = sm.ID
						other := docsbot.Document{UserID: docsbottest.TestUserID, Status: docsbot.StatusSaved, BackupStatus: docsbot.BackupBackedUp, StatusMessageID: sm.ID}
						repo.Seed(other)
					}
					id := repo.Seed(tt.doc).ID
					buttons := outcome.buttons
					if tt.open {
						b.ProcessUpdate(ctx, dataCallback("d:oc:"+string(id)+":l:other:1"))
						buttons = append(slices.Clone(buttons), toList)
					}
					finish := func() {
						doc := repo.Docs[id]
						outcome.apply(&doc)
						repo.Docs[id] = doc
						require.NoError(t, n.UploadOutcome(ctx, docsbottest.TestUserID, id))
					}
					if fast {
						e.api.beforeEdit = finish
					}

					b.ProcessUpdate(ctx, dataCallback("d:rt:"+string(id)))
					if !fast {
						finish()
					}

					edits := e.api.callsOf("editMessageText")
					card := edits[len(edits)-1]
					require.Equal(t, "7", card.messageID)
					require.Equal(t, "📁 <b>Полис</b>\nДругое\n\n"+outcome.want, telegram.Glyphs(card.text))
					require.Equal(t, buttons, telegram.Labels(t, card.markup))
					require.Empty(t, e.api.callsOf("sendMessage"), "the outcome is told once")
				})
			}
		}
	}
}

// A press with no cloud to upload to claims nothing. The answer sends to
// /settings, and the message is drawn as it is now, without the button; once the
// cloud is back the same press works.
func TestRetry_needsACloud(t *testing.T) {
	const note = "Чтобы повторить загрузку, проверь облако в /settings."
	failed := docsbot.Document{BackupStatus: docsbot.BackupFailed, BackupReason: docsbot.BackupReasonQuota}
	lost := docsbot.Document{BackupStatus: docsbot.BackupBackedUp, BackupProvider: docsbot.ProviderGoogle, RemoteID: "f1", SyncStatus: docsbot.SyncMissing}
	byDocument := func(doc docsbot.Document) string { return "d:rt:" + string(doc.ID) }
	byStatus := func(doc docsbot.Document) string { return "d:rsm:" + string(doc.StatusMessageID) }
	tests := []struct {
		name   string
		doc    docsbot.Document
		n      int                // documents of the message
		status docsbot.StatusKind // "" is no status message
		data   func(docsbot.Document) string
	}{
		{"batch", failed, 3, docsbot.StatusBatch, byStatus},
		{"live card", failed, 1, docsbot.StatusSingle, byStatus},
		{"notice of a failed upload", failed, 1, "", byDocument},
		{"lost file", lost, 1, "", byDocument},
	}
	for _, tt := range tests {
		for _, cloud := range docsbottest.UnreadyClouds() {
			t.Run(tt.name+"/"+cloud.Name, func(t *testing.T) {
				b, sent, repo := newBotWith(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{IsConnected: true})
				ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
				if tt.status != "" {
					sm, err := repo.Status.Create(ctx, docsbottest.TestUserID, 100, 7, tt.status)
					require.NoError(t, err)
					tt.doc.StatusMessageID = sm.ID
				}
				tt.doc.UserID, tt.doc.Status, tt.doc.Category, tt.doc.Title = docsbottest.TestUserID, docsbot.StatusSaved, docsbot.CatOther, "Полис"
				var press *models.Update
				for range tt.n {
					press = dataCallback(tt.data(repo.Seed(tt.doc)))
				}
				before := maps.Clone(repo.Docs)
				cloud.Set(repo)

				b.ProcessUpdate(ctx, press)

				require.Equal(t, before, repo.Docs)
				require.Equal(t, []string{telegram.ToastCloudNotReady}, sent.answers)
				require.Empty(t, sent.texts)
				require.Len(t, sent.edits, 1)
				if tt.doc.InDrive() && repo.Account == "" {
					require.Contains(t, sent.edits[0], "Не удалось подтвердить аккаунт копии", "the card says why by itself")
				} else {
					require.Contains(t, sent.edits[0], note)
				}
				require.NotContains(t, sent.editMarkups[0], press.CallbackQuery.Data, "the button is gone")

				repo.Reconnect()
				b.ProcessUpdate(ctx, press)

				require.Equal(t, "", last(sent.answers))
				require.NotContains(t, last(sent.edits), note)
				for _, doc := range repo.Docs {
					require.Equal(t, docsbot.BackupPending, doc.BackupStatus)
				}
			})
		}
	}
}

func TestRetry_notFailedShowsQuietToast(t *testing.T) {
	for _, st := range []docsbot.BackupStatus{docsbot.BackupBackedUp, docsbot.BackupUploading, docsbot.BackupPending} {
		t.Run(string(st), func(t *testing.T) {
			b, sent, repo := newBotWith(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{IsConnected: true, ExistsRes: true})
			ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
			doc := repo.Seed(docsbot.Document{UserID: docsbottest.TestUserID, Status: docsbot.StatusSaved, BackupStatus: st})

			b.ProcessUpdate(ctx, dataCallback("d:rt:"+string(doc.ID)))

			require.Equal(t, []string{telegram.ToastNotRetryable}, sent.answers)
			require.Empty(t, sent.edits, "the card must not be rewritten")
			require.Empty(t, sent.texts, "and no extra message is sent")
			require.Equal(t, st, repo.Docs[doc.ID].BackupStatus)
		})
	}
}

// A lost file of another cloud or account is not uploaded again; the old button
// says so, and the card, redrawn, has none.
func TestRetry_lostCopyElsewhere(t *testing.T) {
	tests := []struct {
		name      string
		provider  docsbot.Provider
		account   docsbot.AccountKey // "" for a copy made before accounts were known
		wantToast string
	}{
		{"another cloud", docsbot.ProviderYandex, docsbottest.AccountA, telegram.ToastCopyElsewhere},
		{"another account", docsbot.ProviderGoogle, "account-b", telegram.ToastCopyElsewhere},
		{"nobody knows whose", docsbot.ProviderGoogle, "", telegram.ToastCopyUnverified},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, sent, repo := newBotWith(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{IsConnected: true})
			ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
			doc := repo.SeedUnverified(docsbot.Document{
				UserID: docsbottest.TestUserID, Status: docsbot.StatusSaved, Category: docsbot.CatOther, Title: "Полис",
				BackupStatus: docsbot.BackupBackedUp, BackupProvider: tt.provider, RemoteID: "f1", SyncStatus: docsbot.SyncMissing,
			})
			doc.BackupAccount = tt.account
			repo.Docs[doc.ID] = doc

			b.ProcessUpdate(ctx, dataCallback("d:rt:"+string(doc.ID)))

			require.Equal(t, doc, repo.Docs[doc.ID], "nothing is claimed")
			require.Equal(t, []string{tt.wantToast}, sent.answers)
			require.Empty(t, sent.texts)
			require.Len(t, sent.edits, 1)
			require.NotContains(t, sent.editMarkups[0], "d:rt:")
		})
	}
}

func TestRetry_foreignDocumentIsIgnored(t *testing.T) {
	b, sent, repo := newBotWith(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{IsConnected: true, ExistsRes: true})
	ctx := tg.ContextWithUserID(t.Context(), "99999999-9999-9999-9999-999999999999")
	doc := repo.Seed(docsbot.Document{UserID: docsbottest.TestUserID, Status: docsbot.StatusSaved, BackupStatus: docsbot.BackupFailed})

	b.ProcessUpdate(ctx, dataCallback("d:rt:"+string(doc.ID)))

	require.Equal(t, docsbot.BackupFailed, repo.Docs[doc.ID].BackupStatus)
	require.Equal(t, []string{telegram.ToastNotRetryable}, sent.answers)
}

func TestRetry_earlyExitsStillAnswerCallback(t *testing.T) {
	t.Run("no user in context", func(t *testing.T) {
		b, sent, _ := newBot(t)

		b.ProcessUpdate(t.Context(), dataCallback("d:rt:doc-1"))

		require.Equal(t, []string{""}, sent.answers)
	})
	t.Run("no document id", func(t *testing.T) {
		b, sent, _ := newBot(t)
		ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)

		b.ProcessUpdate(ctx, dataCallback("d:rt"))

		require.Equal(t, []string{""}, sent.answers)
	})
}

func TestRetrySync(t *testing.T) {
	tests := []struct {
		name       string
		doc        docsbot.Document
		user       string
		data       func(docsbot.DocumentID) string
		press      func(*models.Update) *models.Update
		wantToast  string
		wantSync   docsbot.SyncStatus
		wantRedraw bool
	}{
		{
			name:       "failed sync is requeued and the card shows the update",
			doc:        docsbot.Document{BackupStatus: docsbot.BackupBackedUp, SyncStatus: docsbot.SyncFailed},
			wantSync:   docsbot.SyncPending,
			wantRedraw: true,
		},
		{
			name:      "sync that did not fail shows the quiet toast",
			doc:       docsbot.Document{BackupStatus: docsbot.BackupBackedUp, SyncStatus: docsbot.SyncOK},
			wantToast: telegram.ToastNotRetryable,
			wantSync:  docsbot.SyncOK,
		},
		{
			name:      "document outside Drive shows the quiet toast",
			doc:       docsbot.Document{BackupStatus: docsbot.BackupFailed, SyncStatus: docsbot.SyncFailed},
			wantToast: telegram.ToastNotRetryable,
			wantSync:  docsbot.SyncFailed,
		},
		{
			name:      "foreign document is ignored",
			doc:       docsbot.Document{BackupStatus: docsbot.BackupBackedUp, SyncStatus: docsbot.SyncFailed},
			user:      "99999999-9999-9999-9999-999999999999",
			wantToast: telegram.ToastNotRetryable,
			wantSync:  docsbot.SyncFailed,
		},
		{
			name:     "no document id",
			doc:      docsbot.Document{BackupStatus: docsbot.BackupBackedUp, SyncStatus: docsbot.SyncFailed},
			data:     func(docsbot.DocumentID) string { return "d:rs" },
			wantSync: docsbot.SyncFailed,
		},
		{
			name:     "message too old to edit",
			doc:      docsbot.Document{BackupStatus: docsbot.BackupBackedUp, SyncStatus: docsbot.SyncFailed},
			press:    inaccessible,
			wantSync: docsbot.SyncFailed,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, sent, repo := newBotWith(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{IsConnected: true, ExistsRes: true})
			user := cmp.Or(tt.user, docsbottest.TestUserID)
			ctx := tg.ContextWithUserID(t.Context(), user)
			tt.doc.UserID, tt.doc.Status = docsbottest.TestUserID, docsbot.StatusSaved
			doc := repo.Seed(tt.doc)
			data := func(id docsbot.DocumentID) string { return "d:rs:" + string(id) }
			if tt.data != nil {
				data = tt.data
			}
			update := dataCallback(data(doc.ID))
			if tt.press != nil {
				update = tt.press(update)
			}

			b.ProcessUpdate(ctx, update)

			require.Equal(t, []string{tt.wantToast}, sent.answers)
			require.Equal(t, tt.wantSync, repo.Docs[doc.ID].SyncStatus)
			require.Empty(t, sent.texts, "no error message is sent")
			if !tt.wantRedraw {
				require.Empty(t, sent.edits, "the card must not be rewritten")
				return
			}
			require.Len(t, sent.edits, 1)
			require.Contains(t, sent.edits[0], fmt.Sprintf(telegram.TextStorageSyncing, telegram.CloudGoogleLoc))
		})
	}
}
