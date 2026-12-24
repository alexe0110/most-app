package telegram_test

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/stickerbot"
	"github.com/alexe0110/most-app/internal/stickerbot/stickerbottest"
	"github.com/alexe0110/most-app/internal/stickerbot/telegram"
)

// The drafts and title waits live in memory. After a restart every old
// button answers "stale" instead of acting on nothing, and text is ordinary.
func TestRestart_oldButtons(t *testing.T) {
	e := defaultEnv(t)
	const tok = "0123456789abcdef"
	for _, data := range []string{
		"st:e:" + tok + ":0", "st:m:" + tok, "st:g:" + tok + ":4x3", "st:b:" + tok,
		"st:re:" + tok, "st:rv:" + tok, "st:add:" + tok + ":1", "st:mm:" + tok + ":1", "st:x:" + tok,
		"st:s:" + tok + ":o", "st:s:" + tok + ":t", "st:s:" + tok + ":2", "st:s:" + tok + ":b",
	} {
		e.press(data)
		require.Equal(t, "Эта картинка устарела — пришли её ещё раз", e.lastToast(), data)
	}
	for _, data := range []string{"st:cp:" + tok, "st:del:" + tok, "st:cvs:" + tok, "st:rns:" + tok, "st:rnx:" + tok} {
		e.press(data)
		require.Contains(t, e.lastToast(), "недоступно", data)
	}
	for _, data := range []string{"st:ae:" + tok + ":0", "st:ax:" + tok, "st:as:" + tok, "st:ar:" + tok} {
		e.press(data)
		require.Contains(t, e.lastToast(), "альбом устарел", data)
	}
	require.Empty(t, e.api.all("editMessageReplyMarkup"), "a stale action cannot clear a newer keyboard")
	require.Empty(t, e.repo.Live(userID))

	e.press("st:p:00000000-0000-0000-0000-000000000000")
	require.Contains(t, e.api.lastText(t).form["text"], "Не нашёл этот пак")
	for _, data := range []string{"st:tc", "st:tc:" + tok} {
		e.press(data)
		require.Contains(t, e.lastToast(), "недоступно")
	}
}

// A preview waits in memory: after a restart its buttons change nothing, and the
// picture sent again starts over.
func TestRestart_preview(t *testing.T) {
	e := defaultEnv(t)
	e.photo("ph1", "")
	e.text("🔥")
	preview := e.api.last(t, "sendPhoto")
	e.resetDialogs()

	for _, data := range preview.data(t) {
		e.press(data)
		require.Contains(t, e.lastToast(), "устарела", data)
	}
	require.Empty(t, e.api.all("editMessageCaption"))
	require.Empty(t, e.sets.Names())

	e.photo("ph1", "")
	e.text("🔥")
	e.confirm()
	require.Equal(t, []int{1}, e.sets.Sizes())
}

// The look of the sticker waits in memory too, and so does the question about its
// text.
func TestRestart_style(t *testing.T) {
	e := newStyleEnv(t)
	e.previewOf("ph1", "🔥")
	screen := e.choose(styleIt, thinIt, styleIt)
	ask := e.choose(addTextIt)
	e.resetDialogs()

	for _, data := range append(screen.data(t), ask.data(t)...) {
		e.press(data)
		require.Contains(t, e.lastToast(), "устарела", data)
	}
	e.text("Мяу")
	require.Contains(t, e.api.lastText(t).form["text"], "Пришли картинку")
	require.Equal(t, []string{"png:ph1", "png:ph1+thin"}, e.conv.made)
	require.Empty(t, e.sets.Names())
}

// So does a mosaic with its grids: nothing is made of a picture chosen before
// the restart.
func TestRestart_mosaicPreview(t *testing.T) {
	e := defaultEnv(t)
	preview := e.mosaicOf("ph1")
	e.resetDialogs()

	for _, data := range preview.data(t) {
		e.press(data)
		require.Equal(t, "Эта картинка устарела — пришли её ещё раз", e.lastToast(), data)
	}
	require.Equal(t, preview, e.api.lastText(t), "the message is left as it is")
	e.requireNothingMade()

	e.mosaic("ph1")
	require.Equal(t, []int{20}, e.sets.Sizes())
}

// A purchase begun before the restart goes on: its button and its invoice name all
// they need. The picture it was for is gone, so the thanks ask for one.
func TestRestart_purchase(t *testing.T) {
	e := salesEnv(t, true)
	e.useUpFree()
	limit := e.mosaicOf("ph1")
	e.resetDialogs()

	e.press(limit.named(t, fiveButton))
	require.Equal(t, "true", e.preCheckout(e.api.last(t, "sendInvoice").form["payload"], 49).form["ok"])
	e.mosaicOf("ph2")
	e.paidFive("ch1")
	back := e.api.lastText(t)
	e.resetDialogs()
	e.press(back.named(t, toMosaic))
	require.Equal(t, "Эта картинка устарела — пришли её ещё раз", e.lastToast())

	e.press(e.mosaicOf("ph2").named(t, makePaid))
	require.Len(t, e.repo.Live(userID), stickerbot.FreeMosaics+1)
}

// The mark of a charge the bot failed to record is lost in a restart, and nothing
// is lost with it: the new process serves nobody until reconciliation has
// recorded every charge of the ledger.
func TestRestart_unrecordedCharge(t *testing.T) {
	e := salesEnv(t, true)
	e.repo.Fail("AddPayment", errors.New("db down"))
	e.paid("ch1")
	e.press("st:buy")
	require.Contains(t, e.api.lastText(t).form["text"], unrecorded)

	e.restart()
	require.Error(t, e.reconcile(invoicePayment("ch1", userTg)), "the database is still down: the process exits")
	e.repo.Fail("AddPayment", nil)
	e.restart()
	require.NoError(t, e.reconcile(invoicePayment("ch1", userTg)))

	until := e.now.Add(stickerbot.ProPeriod)
	require.Equal(t, until, e.repo.SettingsByUser[userID].ProUntil, "what was paid for is there")
	require.Empty(t, e.api.all("sendInvoice"))
	e.press("st:buy")
	require.Len(t, e.api.all("sendInvoice"), 1)
}

// A process that died after Telegram made the mosaic's set left the attempt in the
// database: the recovery of the next one stores the pack and gives the user the
// link, once.
func TestRestart_mosaicBeingMade(t *testing.T) {
	e := defaultEnv(t)
	preview := e.mosaicOf("ph1")
	e.repo.Fail("CreatePack", errors.New("the process died"))
	e.press(preview.named(t, makeIt))
	require.Empty(t, e.repo.Live(userID))
	e.repo.Fail("CreatePack", nil)
	e.resetDialogs()

	e.recoverMosaics() // right after the start: too early to tell
	require.Empty(t, e.repo.Live(userID))
	require.Empty(t, e.notices())

	e.now = e.now.Add(20 * time.Minute)
	e.recoverMosaics()
	e.recoverMosaics()

	pack := e.repo.Live(userID)
	require.Len(t, pack, 1)
	require.Equal(t, e.sets.Names(), []string{pack[0].Name})
	require.Len(t, e.notices(), 1)
	require.Contains(t, e.api.last(t, "sendMessage").form["reply_markup"], pack[0].Link())
}

// Albums live in memory. After a restart one whose parts were still coming is
// gone without a word, the buttons of the others only say so, and an album sent
// again starts over.
func TestRestart_albums(t *testing.T) {
	e := newAlbumEnv(t)
	asks := e.ready(2)
	e.conv.On("f4", func() error { return errors.New("boom") })
	e.arrive("failed", photoPart(3, "🔥"), photoPart(4, ""))
	e.timer.fire()
	retry := e.api.lastText(t).button(t, "st:ar:")
	e.arrive("coming", photoPart(5, "🔥"), photoPart(6, ""))
	e.resetDialogs()

	e.timer.fire()
	for _, data := range []string{asks, retry} {
		e.tap(data)
		require.Contains(t, e.lastToast(), "альбом устарел")
	}
	require.Equal(t, files(3, 4), e.conv.Rendered())

	e.tap(e.ready(2))
	require.Equal(t, []int{3}, e.sets.Sizes())
}

// The buttons of /packs carry all they need, so they outlive a restart.
func TestRestart_packPages(t *testing.T) {
	e := defaultEnv(t)
	packs := e.seedPacks(stickerbot.KindStickers, 10)
	e.text("/packs")
	next := e.api.lastText(t).button(t, "st:list:")

	e.resetDialogs()
	e.press(next)

	open := e.api.lastText(t).button(t, "st:p:"+string(packs[0])+":s2")
	e.press(open)
	require.Contains(t, e.api.lastText(t).data(t), "st:list:s2")
}

// A rename waits and is previewed in memory. After a restart the typed title is
// ordinary text and the preview saves nothing; the card's buttons still work.
func TestRestart_rename(t *testing.T) {
	e := defaultEnv(t)
	card := e.ownPack()
	rename := card.named(t, "✏️ Переименовать")
	e.press(rename)
	cancel := e.api.lastText(t).named(t, "Отмена")
	e.resetDialogs()
	e.text("Псы")
	require.Contains(t, e.api.lastText(t).form["text"], "Пришли картинку")
	e.press(cancel)
	require.Contains(t, e.lastToast(), "недоступно")

	e.press(rename)
	e.text("Псы")
	preview := e.api.lastText(t)
	e.resetDialogs()
	for _, button := range []string{"Сохранить", "Отмена"} {
		e.press(preview.named(t, button))
		require.Contains(t, e.lastToast(), "недоступно", button)
	}
	require.Zero(t, e.sets.Count("SetTitle"))

	e.press(card.named(t, "🖼 Обложка"))
	e.press(e.api.lastText(t).named(t, "Сбросить обложку"))
	require.Contains(t, e.api.lastText(t).form["text"], "Сбросил обложку")
}

func TestReacquiredIntakeForgetsSupportPrompt(t *testing.T) {
	for _, cmd := range []string{"/feedback", "/paysupport"} {
		t.Run(cmd, func(t *testing.T) {
			e := defaultEnv(t)
			e.text(cmd)
			e.resetDialogs()
			e.text("привет")
			require.Empty(t, e.copies())
			require.Empty(t, e.sentTo(supportChat))
		})
	}
}

// Payment picks and the support mode live in memory. After a restart a pick's
// button tells the user to send /paysupport again and arms nothing, a lost
// prompt's cancel only says so, and the next message is ordinary.
func TestRestart_supportState(t *testing.T) {
	e := defaultEnv(t)
	for _, data := range []string{"st:ps:0123456789abcdef:0", "st:ps:0123456789abcdef:n"} {
		e.press(data)
		require.Contains(t, e.lastToast(), "/paysupport ещё раз", data)
	}
	e.press("st:fbx")
	require.Equal(t, "Хорошо, ничего не отправил.", e.api.last(t, "editMessageText").form["text"])

	e.text("привет")

	require.Empty(t, e.copies())
	require.Empty(t, e.sentTo(supportChat))
}

// The ledger cursor lives in memory. After a restart the first pass reads the
// whole ledger from 0 again and finds every charge and refund recorded.
func TestRestart_reconcileFromStart(t *testing.T) {
	ctx := t.Context()
	ledger := ledgerAPI(t, map[int][]ledgerRow{
		0:   fullPage(invoicePayment("paid", 100), invoiceRefund("returned", 200)),
		100: {invoicePayment("returned", 200), invoicePayment("case", 300)},
	})
	repo := stickerbottest.NewFakeRepo(ledgerNow)
	users := payers(100, 200) // 300 has no profile: a support case
	before, err := ledger.Reconcile(ctx, ledgerDeps(ledger, repo, users), 0)
	require.NoError(t, err)
	state, notices := dbOf(repo), len(ledger.api.all("sendMessage"))
	writes := repo.Count("AddPayment") + repo.Count("RefundPayment")

	pass, err := ledger.Reconcile(ctx, ledgerDeps(ledger, repo, users), 0)

	require.NoError(t, err)
	require.Equal(t, telegram.Pass{Next: before.Next, OpenCases: 1}, pass)
	require.Equal(t, state, dbOf(repo))
	require.Equal(t, writes, repo.Count("AddPayment")+repo.Count("RefundPayment"), "nothing is written")
	require.Len(t, ledger.api.all("sendMessage"), notices, "nothing is sent")
}

func TestStrangerCannotUseDraft(t *testing.T) {
	e := defaultEnv(t)
	e.photo("ph1", "")
	btn := e.api.last(t, "sendMessage").button(t, "st:e:")

	e.send(strangerPress(btn))
	require.Contains(t, e.lastToast(), "недоступно")
	e.press(btn)
	preview := e.api.lastText(t)
	for _, data := range preview.data(t) {
		e.send(strangerPress(data))
		require.Contains(t, e.lastToast(), "недоступно")
	}
	require.Empty(t, e.repo.Live(userID))
	e.press(preview.named(t, addIt))
	require.Len(t, e.repo.Live(userID), 1, "the owner's tap still works")
}

func TestMalformedData(t *testing.T) {
	e := defaultEnv(t)
	malformed := []string{
		"st:e:x", "st:e:tok:99", "st:add:tok", "st:add:tok:-1", "st:g:tok:ax3", "st:g:tok:11x1", "st:mm:tok", "st:mm:tok:x", "st:zz",
		"st:list:", "st:list:x1", "st:g:tok:99999999999999999999x1", "st:g:tok:2x1:n:n", "st:g::n",
		"st:mm:tok:99999999999999999999", "st:list:s", "st:list:s0", "st:list:m-1", "st:list:s01", "st:list:s1:2", "st:lists1",
		"st:s:", "st:s:tok", "st:s:tok:zz", "st:s::o",
	}
	for _, data := range malformed {
		e.press(data)
	}
	require.Len(t, e.api.all("answerCallbackQuery"), len(malformed))
	require.Empty(t, e.api.all("editMessageText"))
}

func TestCanceledTitleStaysCanceledAfterRestart(t *testing.T) {
	e := defaultEnv(t)
	e.text("/newpack Коты")
	e.text("/newpack")
	e.press(e.api.last(t, "sendMessage").button(t, "st:tc"))
	e.resetDialogs()
	e.photo("ph1", "🔥")
	require.Equal(t, "Мои стикеры @"+botName, e.repo.Live(userID)[0].Title)
}

func TestTitleCancelBeforeRestartBecomesStale(t *testing.T) {
	e := defaultEnv(t)
	e.text("/newpack Коты")
	e.text("/newpack")
	cancel := e.api.last(t, "sendMessage").button(t, "st:tc")
	e.resetDialogs()
	e.press(cancel)
	require.Contains(t, e.lastToast(), "недоступно")
	require.Equal(t, "Коты", e.repo.SettingsByUser[userID].NextTitle)
	e.text("/newpack")
	e.press(e.api.last(t, "sendMessage").button(t, "st:tc"))
	require.Empty(t, e.repo.SettingsByUser[userID].NextTitle)
}
