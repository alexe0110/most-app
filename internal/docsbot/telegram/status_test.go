package telegram_test

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/docsbottest"
	"github.com/alexe0110/most-app/internal/docsbot/telegram"
	"github.com/alexe0110/most-app/internal/platform/tg"
)

// batchRunning heads a batch status message while uploads to Google Drive run.
var batchRunning = fmt.Sprintf(telegram.TextStatusRunning, telegram.CloudGoogleAcc)

// statusEdits keeps only edits of the batch status message.
func statusEdits(c *capture) []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []string
	for _, e := range c.edits {
		if strings.Contains(e, batchRunning) {
			out = append(out, e)
		}
	}
	return out
}

func seedPending(repo *docsbottest.FakeRepo, n int) []docsbot.DocumentID {
	var ids []docsbot.DocumentID
	for i := 0; i < n; i++ {
		d := repo.Seed(docsbot.Document{
			UserID: docsbottest.TestUserID, Status: docsbot.StatusPending, Kind: docsbot.KindDocument,
			Title: fmt.Sprintf("file%d.pdf", i), TgFileID: fmt.Sprintf("f%d", i), TgFileUniqueID: fmt.Sprintf("u%d", i),
		})
		ids = append(ids, d.ID)
	}
	return ids
}

// pick sends a category choice for the document from picker message msgID.
func pick(ctx context.Context, b *bot.Bot, id docsbot.DocumentID, msgID int) {
	b.ProcessUpdate(ctx, dataCallbackMsg(msgID, "d:cat:"+string(id)+":"+string(docsbot.CatOther)))
}

func TestChooseCategory_driveOn_oneFileBecomesLiveCard(t *testing.T) {
	b, sent, repo := newBotWith(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{IsConnected: true, ExistsRes: true})
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	id := seedPending(repo, 1)[0]

	pick(ctx, b, id, 11)

	require.Len(t, sent.texts, 1, "the picker is edited, only the first-document hint is new")
	require.Contains(t, sent.texts[0], "Чтобы найти его потом")
	require.Len(t, sent.edits, 1)
	require.Equal(t, "📁 <b>file0.pdf</b>\nДругое\n\n☁️ Загружаю на Google Диск…", telegram.Glyphs(sent.edits[0]))
	require.NotEmpty(t, repo.Docs[id].StatusMessageID)
	sm, err := repo.Status.ByID(t.Context(), docsbottest.TestUserID, repo.Docs[id].StatusMessageID)
	require.NoError(t, err)
	require.Equal(t, docsbot.StatusSingle, sm.Kind)
	require.Equal(t, 11, sm.MessageID)

	expires := serviceToday().AddDate(1, 0, 0)
	b.ProcessUpdate(ctx, dataCallbackMsg(11, "d:rms:"+string(id)+":"+expires.Format("20060102")+":0"))
	require.Contains(t, last(sent.edits), "Напомню "+expires.Format("02.01.2006"))
	require.Contains(t, last(sent.edits), "Загружаю на Google Диск…", "still the live status")
}

func TestChooseCategory_driveOn_manyFilesShareOneBatch(t *testing.T) {
	b, sent, repo := newBotWith(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{IsConnected: true, ExistsRes: true})
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	ids := seedPending(repo, 5)

	for i, id := range ids {
		pick(ctx, b, id, 11+i)
	}

	require.Len(t, sent.texts, 1, "pickers are edited or deleted, only the first-document hint is new")
	require.Equal(t, 3, sent.deletes, "pickers of files 3..5 are retired")

	first, err := repo.Status.ByID(t.Context(), docsbottest.TestUserID, repo.Docs[ids[0]].StatusMessageID)
	require.NoError(t, err)
	require.Equal(t, docsbot.StatusSingle, first.Kind, "the first card stays a card")
	require.False(t, has(sent.edits[:1], batchRunning))

	batches := statusEdits(sent)
	require.Len(t, batches, 4, "file 2 opens the batch, files 3..5 refresh it")
	last := batches[len(batches)-1]
	require.Contains(t, last, "<b>Сохранил 4 документа в категории «Другое».</b>\n"+fmt.Sprintf(telegram.TextStatusProgress, 0, 4))

	smIDs := map[docsbot.StatusMessageID]bool{}
	for _, d := range repo.Docs {
		require.NotEmpty(t, d.StatusMessageID)
		smIDs[d.StatusMessageID] = true
	}
	require.Len(t, smIDs, 2)
}

func TestChooseCategory_driveOn_closedBatchOpensNewCard(t *testing.T) {
	b, sent, repo := newBotWith(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{IsConnected: true, ExistsRes: true})
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	ids := seedPending(repo, 2)

	pick(ctx, b, ids[0], 11)
	// The worker finished the only line, which closes the message.
	first := repo.Docs[ids[0]].StatusMessageID
	require.NoError(t, closeStatus(t, repo, first))

	pick(ctx, b, ids[1], 12)
	require.Empty(t, statusEdits(sent), "after completion the next file is a card again")
	require.Len(t, sent.edits, 2)
	require.NotEqual(t, first, repo.Docs[ids[1]].StatusMessageID)
}

func TestChooseCategory_driveOff_pickerBecomesCard(t *testing.T) {
	b, sent, repo := newBot(t)
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)

	for i, id := range seedPending(repo, 3) {
		pick(ctx, b, id, 11+i)
	}

	require.Len(t, sent.edits, 3)
	for i, e := range sent.edits {
		require.Equal(t, fmt.Sprintf("📁 <b>file%d.pdf</b>\nДругое\n\n☁️ Telegram", i), telegram.Glyphs(e))
	}
	hints := 0
	for _, text := range sent.texts {
		if strings.Contains(text, "Чтобы найти его потом") {
			hints++
		}
	}
	require.Equal(t, 1, hints, "only the first document gets the hint")
	require.Empty(t, statusEdits(sent))
	for _, d := range repo.Docs {
		require.Empty(t, d.StatusMessageID)
	}
}

// newSM opens a batch status message of the test user.
func newSM(t *testing.T, repo *docsbottest.FakeRepo) docsbot.StatusMessageID {
	t.Helper()
	sm, err := repo.Status.Create(t.Context(), docsbottest.TestUserID, 100, 70, docsbot.StatusBatch)
	require.NoError(t, err)
	return sm.ID
}

func closeStatus(t *testing.T, repo *docsbottest.FakeRepo, id docsbot.StatusMessageID) error {
	t.Helper()
	return repo.Status.Close(t.Context(), docsbottest.TestUserID, id)
}

func retryUpdate(smID docsbot.StatusMessageID) *models.Update {
	return dataCallback("d:rsm:" + string(smID))
}

func TestRetryBatch_requeuesFailedAndRedraws(t *testing.T) {
	b, sent, repo := newBotWith(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{IsConnected: true, ExistsRes: true})
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)

	sm := newSM(t, repo)
	repo.Seed(docsbot.Document{UserID: docsbottest.TestUserID, Title: "bad.pdf", BackupStatus: docsbot.BackupFailed, StatusMessageID: sm})
	repo.Seed(docsbot.Document{UserID: docsbottest.TestUserID, Title: "ok.pdf", BackupStatus: docsbot.BackupBackedUp, RemoteID: "F", StatusMessageID: sm})

	b.ProcessUpdate(ctx, retryUpdate(sm))

	edits := statusEdits(sent)
	require.Len(t, edits, 1)
	require.Contains(t, edits[0], "ok.pdf", "the transferred document stays listed")
	require.NotContains(t, edits[0], "bad.pdf", "the failed document is back in progress")
	require.Contains(t, edits[0], fmt.Sprintf(telegram.TextStatusProgress, 1, 2))
	require.Equal(t, []string{""}, sent.answers, "no toast for a successful retry")
}

// The number on the retry button is how many uploads the press repeats.
func TestRetryBatch_countIsWhatItRepeats(t *testing.T) {
	b, sent, repo := newBotWith(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{IsConnected: true, ExistsRes: true})
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	sm := newSM(t, repo)
	failed := func(reason docsbot.BackupReason) docsbot.Document {
		return docsbot.Document{BackupStatus: docsbot.BackupFailed, BackupReason: reason}
	}
	for _, doc := range []docsbot.Document{
		failed(""), failed(docsbot.BackupReasonQuota), failed(docsbot.BackupReasonRevoked), failed(docsbot.BackupReasonUnavailable),
		failed(docsbot.BackupReasonUncertain), failed(docsbot.BackupReasonManual), failed(docsbot.BackupReasonIndependent),
		{BackupStatus: docsbot.BackupBackedUp, RemoteID: "F1"}, {BackupStatus: docsbot.BackupBackedUp, RemoteID: "F2", SyncStatus: docsbot.SyncMissing},
		{BackupStatus: docsbot.BackupTooLarge}, {BackupStatus: docsbot.BackupNone}, {BackupStatus: docsbot.BackupUploading},
	} {
		doc.UserID, doc.Status, doc.Category, doc.StatusMessageID = docsbottest.TestUserID, docsbot.StatusSaved, docsbot.CatOther, sm
		repo.Seed(doc)
	}
	elsewhere := failed(docsbot.BackupReasonQuota)
	elsewhere.UserID, elsewhere.Status = docsbottest.TestUserID, docsbot.StatusSaved
	elsewhere = repo.Seed(elsewhere)
	pick(ctx, b, seedPending(repo, 1)[0], 11) // joins the open batch, which draws it

	require.Equal(t, []string{"Повторить загрузку (4)"}, telegram.Labels(t, last(sent.editMarkups)))
	before := map[docsbot.DocumentID]docsbot.Document{}
	for id, doc := range repo.Docs {
		before[id] = doc
	}

	b.ProcessUpdate(ctx, retryUpdate(sm))

	repeated := 0
	for id, doc := range repo.Docs {
		if doc.BackupStatus == before[id].BackupStatus {
			require.False(t, id != elsewhere.ID && doc.UploadRetryable(), "left behind: %+v", doc)
			continue
		}
		require.Equal(t, docsbot.BackupPending, doc.BackupStatus)
		require.True(t, before[id].UploadRetryable(), "%+v", before[id])
		repeated++
	}
	require.Equal(t, 4, repeated)
	require.Equal(t, docsbot.BackupFailed, repo.Docs[elsewhere.ID].BackupStatus, "another message's upload")
	require.NotContains(t, last(sent.editMarkups), "d:rsm:", "nothing is left to repeat")
}

// A button that has outlived its failures repeats nothing: the message is drawn
// as it is now, and the answer says so.
func TestRetryBatch_nothingLeft(t *testing.T) {
	tests := []struct {
		name string
		doc  docsbot.Document
		want string // the redrawn message
	}{
		{"uploaded meanwhile", docsbot.Document{BackupStatus: docsbot.BackupBackedUp, RemoteID: "F1"}, "<b>Загрузил 1 документ на Google Диск</b>"},
		{"already repeated", docsbot.Document{BackupStatus: docsbot.BackupPending}, batchRunning},
		{"the outcome is unknown", docsbot.Document{BackupStatus: docsbot.BackupFailed, BackupReason: docsbot.BackupReasonUncertain}, "Не удалось проверить загрузку: «Акт»"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, sent, repo := newBotWith(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{IsConnected: true, ExistsRes: true})
			sm := newSM(t, repo)
			tt.doc.UserID, tt.doc.Status, tt.doc.Title, tt.doc.StatusMessageID = docsbottest.TestUserID, docsbot.StatusSaved, "Акт", sm
			doc := repo.Seed(tt.doc)

			b.ProcessUpdate(tg.ContextWithUserID(t.Context(), docsbottest.TestUserID), retryUpdate(sm))

			require.Equal(t, []string{telegram.ToastNothingToRetry}, sent.answers)
			require.Len(t, sent.edits, 1)
			require.Contains(t, sent.edits[0], tt.want)
			require.NotContains(t, sent.editMarkups[0], "d:rsm:")
			require.Empty(t, sent.texts)
			require.Equal(t, tt.doc.BackupStatus, repo.Docs[doc.ID].BackupStatus)
		})
	}
}

// Someone else's status message, or one the bot has forgotten since, is neither
// redrawn nor retried.
func TestRetryBatch_unknownMessageIsIgnored(t *testing.T) {
	tests := []struct {
		name, user string
		forgotten  bool
	}{
		{"someone else's", "99999999-9999-9999-9999-999999999999", false},
		{"forgotten", docsbottest.TestUserID, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, sent, repo := newBotWith(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{IsConnected: true, ExistsRes: true})
			sm := newSM(t, repo)
			bad := repo.Seed(docsbot.Document{UserID: docsbottest.TestUserID, Title: "bad.pdf", BackupStatus: docsbot.BackupFailed, StatusMessageID: sm})
			if tt.forgotten {
				sm = "forgotten"
			}

			b.ProcessUpdate(tg.ContextWithUserID(t.Context(), tt.user), retryUpdate(sm))

			require.Empty(t, sent.edits)
			require.Empty(t, sent.texts)
			require.Equal(t, []string{telegram.ToastNothingToRetry}, sent.answers)
			require.Equal(t, docsbot.BackupFailed, repo.Docs[bad.ID].BackupStatus)
		})
	}
}

func TestTransfer_editsOfferIntoStatusMessage(t *testing.T) {
	b, sent, repo := newBotWith(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{IsConnected: true, ExistsRes: true})
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	for i := 0; i < 3; i++ {
		repo.Seed(docsbot.Document{UserID: docsbottest.TestUserID, Status: docsbot.StatusSaved, Category: docsbot.CatOther, Title: fmt.Sprintf("f%d", i)})
	}

	b.ProcessUpdate(ctx, dataCallbackMsg(21, "d:try"))

	require.Empty(t, sent.texts, "no per-document or extra message")
	require.Len(t, sent.edits, 1)
	require.Contains(t, sent.edits[0], batchRunning+"\n\n"+fmt.Sprintf(telegram.TextStatusProgress, 0, 3))
}

func TestTransfer_nothingToTransfer(t *testing.T) {
	b, sent, _ := newBotWith(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{IsConnected: true, ExistsRes: true})
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)

	b.ProcessUpdate(ctx, dataCallbackMsg(21, "d:try"))

	require.Len(t, sent.edits, 1)
	require.Contains(t, sent.edits[0], fmt.Sprintf(telegram.TextNothingToTransfer, telegram.CloudGoogleLoc))
}

func TestRetryAll_editsSettingsIntoStatusMessage(t *testing.T) {
	b, sent, repo := newBotWith(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{IsConnected: true, ExistsRes: true})
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	repo.Seed(docsbot.Document{UserID: docsbottest.TestUserID, Status: docsbot.StatusSaved, BackupStatus: docsbot.BackupFailed, Title: "x"})

	b.ProcessUpdate(ctx, dataCallbackMsg(22, "d:rta"))

	require.Len(t, sent.edits, 1)
	require.Contains(t, sent.edits[0], batchRunning+"\n\n"+fmt.Sprintf(telegram.TextStatusProgress, 0, 1))
}

// nudges counts the connect-Drive offers among sent messages.
func nudges(c *capture) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := 0
	for _, m := range c.texts {
		if strings.Contains(m, "Куда сохранять") {
			n++
		}
	}
	return n
}

func TestChooseCategory_driveOff_nudgeOnlyOnFirstAndFifth(t *testing.T) {
	b, sent, repo := newBot(t)
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	ids := seedPending(repo, 6)

	var after []int
	for i, id := range ids {
		pick(ctx, b, id, 11+i)
		after = append(after, nudges(sent))
	}

	require.Equal(t, []int{1, 1, 1, 1, 2, 2}, after, "nudge after the 1st and 5th document only")
	require.Len(t, sent.edits, 6, "every picker became a card in place")
}

func TestChooseCategory_driveOn_neverNudges(t *testing.T) {
	b, sent, repo := newBotWith(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{IsConnected: true, ExistsRes: true})
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)

	for i, id := range seedPending(repo, 5) {
		pick(ctx, b, id, 11+i)
	}
	require.Zero(t, nudges(sent))
}

func TestTransfer_manyDocsShareOneStatusMessage(t *testing.T) {
	b, sent, repo := newBotWith(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{IsConnected: true, ExistsRes: true})
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	var seeded []docsbot.DocumentID
	for i := 0; i < 7; i++ {
		d := repo.Seed(docsbot.Document{UserID: docsbottest.TestUserID, Status: docsbot.StatusSaved, Category: docsbot.CatOther, Title: fmt.Sprintf("f%d", i)})
		seeded = append(seeded, d.ID)
	}

	b.ProcessUpdate(ctx, dataCallbackMsg(21, "d:try"))

	require.Empty(t, sent.texts, "one status message, no per-document notices")
	require.Len(t, sent.edits, 1)
	require.Contains(t, sent.edits[0], batchRunning+"\n\n"+fmt.Sprintf(telegram.TextStatusProgress, 0, 7))
	smIDs := map[docsbot.StatusMessageID]bool{}
	for _, id := range seeded {
		require.NotEmpty(t, repo.Docs[id].StatusMessageID)
		smIDs[repo.Docs[id].StatusMessageID] = true
	}
	require.Len(t, smIDs, 1)
	sm, err := repo.Status.ByID(t.Context(), docsbottest.TestUserID, repo.Docs[seeded[0]].StatusMessageID)
	require.NoError(t, err)
	require.Equal(t, docsbot.StatusTransfer, sm.Kind)
	require.Equal(t, 21, sm.MessageID)
}

func TestRetryAll_nothingFailed(t *testing.T) {
	b, sent, repo := newBotWith(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{IsConnected: true, ExistsRes: true})
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	repo.Seed(docsbot.Document{UserID: docsbottest.TestUserID, Status: docsbot.StatusSaved, BackupStatus: docsbot.BackupBackedUp, Title: "x"})

	b.ProcessUpdate(ctx, dataCallbackMsg(22, "d:rta"))

	require.Empty(t, sent.texts)
	require.Len(t, sent.edits, 1)
	require.Contains(t, sent.edits[0], telegram.TextNoFailed)
}

func TestTransfer_otherUsersDocsAreNotTouched(t *testing.T) {
	b, sent, repo := newBotWith(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{IsConnected: true, ExistsRes: true})
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	other := repo.Seed(docsbot.Document{UserID: "other-user", Status: docsbot.StatusSaved, Category: docsbot.CatOther, Title: "theirs"})

	b.ProcessUpdate(ctx, dataCallbackMsg(21, "d:try"))

	require.Empty(t, repo.Docs[other.ID].StatusMessageID)
	require.Contains(t, sent.edits[0], fmt.Sprintf(telegram.TextNothingToTransfer, telegram.CloudGoogleLoc))
}

func TestLogs_retryAllAndUploadStartWithoutLeaks(t *testing.T) {
	var sink lockedBuffer
	log := slog.New(slog.NewJSONHandler(&sink, &slog.HandlerOptions{Level: slog.LevelDebug}))
	b, _, repo := newBotWith(t, log, docsbottest.FakeStorage{IsConnected: true, ExistsRes: true})
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	repo.Seed(docsbot.Document{UserID: docsbottest.TestUserID, Status: docsbot.StatusSaved, BackupStatus: docsbot.BackupFailed, Title: "СекретныйTITLE"})

	b.ProcessUpdate(ctx, dataCallbackMsg(22, "d:rta"))

	out := sink.String()
	require.Contains(t, out, "retry all")
	require.Contains(t, out, `"count":1`)
	for _, leak := range []string{"СекретныйTITLE", "123:ABC", "chat_id", "tg_user_id"} {
		require.NotContains(t, out, leak)
	}
}
