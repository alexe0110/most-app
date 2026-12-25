package converter_test

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/docsbottest"
	"github.com/alexe0110/most-app/internal/docsbot/telegram/converter"
	"github.com/alexe0110/most-app/internal/platform/convert"
	"github.com/alexe0110/most-app/internal/platform/tg"
)

// encryptedPDF protects word.pdf; an empty user password leaves only the owner
// password, so the file still reads in full.
func encryptedPDF(t *testing.T, userPW string) []byte {
	t.Helper()
	// The default configuration reads pdfcpu's global state, which convert sets up in
	// parallel tests.
	conf := model.NewStatelessConfiguration()
	conf.UserPW, conf.OwnerPW = userPW, "owner-pw"
	var out bytes.Buffer
	require.NoError(t, api.Encrypt(t.Context(), bytes.NewReader(fixtureFile(t, "word.pdf")), &out, conf))
	return out.Bytes()
}

// A file with no clean button says why, and a stale «🧹 Очистить» on it gets the
// same answer with «← Назад» alone: no copy, no keep buttons.
func TestInfoFlow_refusedFileGetsNoCopy(t *testing.T) {
	t.Parallel()
	clean, err := convert.Strip(t.Context(), fixtureFile(t, "gps.jpg"))
	require.NoError(t, err)
	tests := []struct {
		name, mime string
		data       []byte
		screen     string // on the info screen
		refusal    string // the answer to a stale press
	}{
		{"nothing found", "image/jpeg", clean, converter.TextInfoClean, converter.TextInfoClean},
		{"signed pdf", "application/pdf", fixtureFile(t, "pdf_active.pdf"), converter.TextInfoSigned, converter.TextInfoSigned},
		{"owner password", "application/pdf", encryptedPDF(t, ""), converter.TextInfoEncryptedOwner, converter.TextInfoEncryptedOwner},
		{"user password: nothing is called clean", "application/pdf", encryptedPDF(t, "user-pw"), converter.TextInfoEncrypted, converter.TextInfoEncrypted},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newConvHarness(t)
			seedFile(h, tt.mime, "IMG_0001", tt.data)

			openInfo(t, h)

			require.Contains(t, h.lastText(), tt.screen)
			require.NotContains(t, h.lastMarkup(), "conv:cl:")
			require.Contains(t, h.lastMarkup(), "conv:x")

			h.bot.ProcessUpdate(infoCtx(t), callbackOn("conv:cl:"+string(infoDocID), infoMsg))

			require.Equal(t, tt.refusal, h.lastShown())
			last := h.editMarkups[len(h.editMarkups)-1]
			require.Contains(t, last, "conv:x")
			require.NotContains(t, last, "conv:cl:")
			require.NotContains(t, last, "conv:kc:")
			require.Empty(t, h.docs, "no copy")
			require.Len(t, h.repo.Events, 1, "only the screen was counted")
		})
	}
}

func TestInfoFlow_cleanSendsACopyWithKeepButtons(t *testing.T) {
	t.Parallel()
	h := newConvHarness(t)
	src := fixtureFile(t, "gps.jpg")
	seedFile(h, "image/jpeg", "Квартира", src)

	cleanFile(t, h)

	sent := h.docs[0]
	require.Equal(t, "Квартира-очищен.jpg", sent.filename)
	require.Contains(t, sent.caption, "Очищенная копия")
	require.Contains(t, sent.caption, "Убрал")
	require.Contains(t, sent.caption, "включая геолокация")
	require.Contains(t, sent.caption, "Проверил копию — не нашёл: EXIF (кроме ориентации), XMP, IPTC и комментарий. Может остаться: ориентация и цветовой профиль.")
	require.True(t, strings.HasSuffix(sent.caption, converter.TextCleanedKeep))
	after, err := convert.Inspect(t.Context(), sent.data)
	require.NoError(t, err)
	require.True(t, after.Clean())
	require.Contains(t, h.docMarkups[0], converter.BtnKeepClean)
	require.Contains(t, h.docMarkups[0], converter.BtnKeepOriginal)
	require.Contains(t, h.editTexts[0], "Обрабатываю", "the info screen becomes the progress message")
	require.NotContains(t, h.editMarkups[0], "conv:", "with no buttons while it works")
	require.Contains(t, h.deleted, infoMsg, "and is removed at the end")
	require.Equal(t, []docsbot.Event{{
		User: docsbottest.TestUserID, Name: docsbot.EventFileCleaned, Props: docsbot.EventProps{Format: docsbot.FormatJPEG},
	}}, h.repo.Events)
	require.Equal(t, "file-Квартира", h.repo.Docs[infoDocID].TgFileID, "nothing is replaced before the choice")
}

func TestInfoFlow_everyButtonFitsTelegramLimit(t *testing.T) {
	t.Parallel()
	h := newConvHarness(t)
	seedFile(h, "image/jpeg", "a", fixtureFile(t, "gps.jpg"))
	openInfo(t, h)
	cleanFile(t, h)

	h.mu.Lock()
	defer h.mu.Unlock()
	checked := 0
	for _, markup := range append(append([]string{}, h.markupBodies...), h.docMarkups...) {
		if markup == "" {
			continue
		}
		var kb struct {
			Rows [][]struct {
				Data string `json:"callback_data"`
			} `json:"inline_keyboard"`
		}
		require.NoError(t, json.Unmarshal([]byte(markup), &kb))
		for _, row := range kb.Rows {
			for _, b := range row {
				require.LessOrEqual(t, len(b.Data), 64, b.Data)
				checked++
			}
		}
	}
	require.GreaterOrEqual(t, checked, 4)
}

func TestInfoFlow_keepCleanedReplacesTheFileThenCategorySavesIt(t *testing.T) {
	t.Parallel()
	h := newConvHarness(t)
	seedFile(h, "image/jpeg", "Квартира", fixtureFile(t, "gps.jpg"))
	tok := cleanFile(t, h)
	ctx := infoCtx(t)
	version := h.repo.Docs[infoDocID].MetaVersion

	h.bot.ProcessUpdate(ctx, callbackOn("conv:kc:"+tok, 60))

	got := h.repo.Docs[infoDocID]
	require.Equal(t, "res-0", got.TgFileID, "the cleaned copy that Telegram stored")
	require.Equal(t, "res-uniq-0", got.TgFileUniqueID)
	require.Equal(t, docsbot.StatusPending, got.Status)
	require.Equal(t, version+1, got.MetaVersion)
	require.Equal(t, "<b>Квартира</b>\nJPG · 64×48 · 2\u00a0КБ\n\nКуда сохранить документ?", leadingIcon.ReplaceAllString(h.lastText(), ""))
	require.Contains(t, h.lastMarkup(), "d:cat:"+string(infoDocID))

	h.bot.ProcessUpdate(ctx, callbackOn("conv:kc:"+tok, 60)) // double tap

	require.Equal(t, version+1, h.repo.Docs[infoDocID].MetaVersion, "replaced once")
	require.Equal(t, converter.TextConvertResultOld, h.lastText())

	h.bot.ProcessUpdate(ctx, callbackOn("d:cat:"+string(infoDocID)+":"+string(docsbot.CatPassport), 61))

	saved := h.repo.Docs[infoDocID]
	require.Equal(t, docsbot.StatusSaved, saved.Status)
	require.Equal(t, docsbot.CatPassport, saved.Category)
	require.Equal(t, "res-0", saved.TgFileID, "the cleaned copy is what is saved")
}

// The kept copy is stored with the facts of its own bytes.
func TestInfoFlow_keepCleanedRecordsWhatTheCopyIs(t *testing.T) {
	t.Parallel()
	pages := pdfPages(t, fixtureFile(t, "word.pdf"))
	size := func(file string) (int, int) {
		w, h, ok := convert.ImageSize(fixtureFile(t, file))
		require.True(t, ok)
		return w, h
	}
	jpgW, jpgH := size("gps.jpg")
	pngW, pngH := size("text.png")
	webpW, webpH := size("exif.webp")
	tests := []struct {
		file, mime           string
		pages, width, height int
	}{
		{"word.pdf", "application/pdf", pages, 0, 0},
		{"pdf_ironpdf.pdf", "application/pdf", 4, 0, 0},
		{"gps.heic", "image/heic", 0, 0, 0}, // the size of a HEIC is not read from its header
		{"gps.jpg", "image/jpeg", 0, jpgW, jpgH},
		{"text.png", "image/png", 0, pngW, pngH},
		{"exif.webp", "image/webp", 0, webpW, webpH},
		{"author.docx", docxMIME, 0, 0, 0},
	}
	for _, tt := range tests {
		t.Run(tt.file, func(t *testing.T) {
			t.Parallel()
			h := newConvHarness(t)
			seedFile(h, tt.mime, "Файл", fixtureFile(t, tt.file))

			h.bot.ProcessUpdate(infoCtx(t), callbackOn("conv:kc:"+cleanFile(t, h), 60))

			got := h.repo.Docs[infoDocID]
			require.Equal(t, "res-0", got.TgFileID)
			require.Equal(t, []int{tt.pages, tt.width, tt.height}, []int{got.PageCount, got.Width, got.Height})
		})
	}
}

// leadingIcon is the custom emoji a message starts with.
var leadingIcon = regexp.MustCompile(`^<tg-emoji [^>]*>[^<]*</tg-emoji> `)

func TestInfoFlow_keepOriginalLeavesTheFile(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		status docsbot.Status
		want   string // the start of the message shown after the choice, its icon aside
	}{
		{"waiting for a category: the picker", docsbot.StatusPending, "<b>Квартира</b>\nJPG · 2\u00a0КБ\n\nКуда сохранить документ?"},
		{"saved: the plain card, no duplicate header", docsbot.StatusSaved, "<b>Квартира</b>\nДругое"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newConvHarness(t)
			seedFile(h, "image/jpeg", "Квартира", fixtureFile(t, "gps.jpg"))
			doc := h.repo.Docs[infoDocID]
			doc.Status, doc.Category = tt.status, docsbot.CatOther
			h.repo.Docs[infoDocID] = doc
			tok := cleanFile(t, h)
			m := keepOrigRe.FindStringSubmatch(h.docMarkups[0])
			require.NotNil(t, m)
			require.Equal(t, tok, m[1])
			ctx := infoCtx(t)

			h.bot.ProcessUpdate(ctx, callbackOn("conv:ko:"+tok, 60))

			require.Equal(t, "file-Квартира", h.repo.Docs[infoDocID].TgFileID)
			require.True(t, strings.HasPrefix(leadingIcon.ReplaceAllString(h.lastShown(), ""), tt.want), "shown %q", h.lastShown())
			require.NotContains(t, h.lastShown(), "уже есть")

			h.bot.ProcessUpdate(ctx, callbackOn("conv:kc:"+tok, 60))

			require.Equal(t, "file-Квартира", h.repo.Docs[infoDocID].TgFileID, "the choice is made once")
			require.Equal(t, converter.TextConvertResultOld, h.lastText())
		})
	}
}

func TestInfoFlow_keepCleanedOfADeletedDocument(t *testing.T) {
	t.Parallel()
	h := newConvHarness(t)
	seedFile(h, "image/jpeg", "a", fixtureFile(t, "gps.jpg"))
	tok := cleanFile(t, h)
	delete(h.repo.Docs, infoDocID)

	h.bot.ProcessUpdate(infoCtx(t), callbackOn("conv:kc:"+tok, 60))

	require.Equal(t, converter.TextGone, h.lastText())
	require.Empty(t, h.repo.Docs, "nothing is resurrected")
}

func TestInfoFlow_someoneElsesDocumentAndTokens(t *testing.T) {
	t.Parallel()
	h := newConvHarness(t)
	seedFile(h, "image/jpeg", "a", fixtureFile(t, "gps.jpg"))
	tok := cleanFile(t, h)
	downloads := len(h.downloads)
	stranger := tg.ContextWithUserID(t.Context(), "22222222-2222-2222-2222-222222222222")
	press := func(data string, msgID int) {
		u := callbackOn(data, msgID)
		u.CallbackQuery.From.ID = 99
		h.bot.ProcessUpdate(stranger, u)
	}

	press("conv:i:"+string(infoDocID), 70)
	require.Equal(t, converter.TextGone, h.lastText())
	press("conv:cl:"+string(infoDocID), 71)
	require.Equal(t, converter.TextGone, h.lastText())
	press("conv:kc:"+tok, 72)
	require.Equal(t, converter.TextConvertResultOld, h.lastText(), "a token belongs to the user it was made for")
	press("conv:ko:"+tok, 73)

	require.Equal(t, downloads, len(h.downloads), "a stranger can't make the bot read the file")
	require.Len(t, h.docs, 1, "and gets no copy")
	require.Equal(t, "file-a", h.repo.Docs[infoDocID].TgFileID)

	// The stranger's own token, for their own document, can't replace either
	// document when the owner presses it.
	const strangerDoc = docsbot.DocumentID("7d2e4a90-1b3c-4d5e-8f60-718293a4b5c6")
	h.serve("file-stranger", fixtureFile(t, "gps.jpg"))
	h.repo.Seed(docsbot.Document{
		ID: strangerDoc, UserID: "22222222-2222-2222-2222-222222222222", Status: docsbot.StatusPending,
		Kind: docsbot.KindDocument, MIME: "image/jpeg", Title: "stranger", TgFileID: "file-stranger",
		TgFileUniqueID: "file-stranger-uniq", FileSize: 1,
	})
	press("conv:cl:"+string(strangerDoc), 74)
	require.Len(t, h.docs, 2)
	m := keepToken.FindStringSubmatch(h.docMarkups[1])
	require.NotNil(t, m)
	h.bot.ProcessUpdate(infoCtx(t), callbackOn("conv:kc:"+m[1], 60))
	require.Equal(t, converter.TextConvertResultOld, h.lastText(), "the owner can't use a stranger's token")
	require.Equal(t, "file-a", h.repo.Docs[infoDocID].TgFileID)
	require.Equal(t, "file-stranger", h.repo.Docs[strangerDoc].TgFileID)

	h.bot.ProcessUpdate(infoCtx(t), callbackOn("conv:kc:"+tok, 60))
	require.Equal(t, "res-0", h.repo.Docs[infoDocID].TgFileID, "the owner's token still works")
	require.Equal(t, "file-stranger", h.repo.Docs[strangerDoc].TgFileID, "and changes only its own document")
}

func TestInfoFlow_sendFailureKeepsTheCleanButton(t *testing.T) {
	t.Parallel()
	h := newConvHarness(t)
	seedFile(h, "image/jpeg", "a", fixtureFile(t, "gps.jpg"))
	h.failDocs = true

	h.bot.ProcessUpdate(infoCtx(t), callbackOn("conv:cl:"+string(infoDocID), infoMsg))

	require.Contains(t, h.lastShown(), "Не удалось отправить файл")
	require.Contains(t, h.editMarkups[len(h.editMarkups)-1], "conv:cl:", "retry is one tap away")
	require.Contains(t, h.editMarkups[len(h.editMarkups)-1], "d:fb:e:convert_info:", "the error offers to report the problem")
	require.Empty(t, h.repo.Events, "a copy that was not delivered is not counted")
}

func TestInfoFlow_doubleTapOnCleanSendsOneCopy(t *testing.T) {
	t.Parallel()
	h := newConvHarness(t)
	seedFile(h, "image/jpeg", "a", fixtureFile(t, "gps.jpg"))
	h.mu.Lock()
	h.gate = make(chan struct{})
	gate := h.gate
	h.mu.Unlock()
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		h.bot.ProcessUpdate(infoCtx(t), callbackOn("conv:cl:"+string(infoDocID), infoMsg))
	}()
	require.Eventually(t, func() bool {
		h.mu.Lock()
		defer h.mu.Unlock()
		return len(h.downloads) > 0
	}, 5*time.Second, 5*time.Millisecond)

	h.bot.ProcessUpdate(infoCtx(t), callbackOn("conv:cl:"+string(infoDocID), infoMsg)) // second tap while the first is busy
	close(gate)
	wg.Wait()

	require.Len(t, h.docs, 1, "one copy however many taps")
	require.Len(t, h.repo.Events, 1)
}

func TestInfoFlow_concurrentTapsOnTheKeepButtons(t *testing.T) {
	t.Parallel()
	h := newConvHarness(t)
	seedFile(h, "image/jpeg", "a", fixtureFile(t, "gps.jpg"))
	tok := cleanFile(t, h)
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			data := "conv:kc:" + tok
			if i%2 == 1 {
				data = "conv:ko:" + tok
			}
			h.bot.ProcessUpdate(infoCtx(t), callbackOn(data, 60+i))
		}()
	}
	wg.Wait()

	got := h.repo.Docs[infoDocID].TgFileID
	require.Contains(t, []string{"file-a", "res-0"}, got, "one choice won, whichever it was")
	h.mu.Lock()
	defer h.mu.Unlock()
	pickers := 0
	for _, text := range h.texts {
		if strings.HasSuffix(text, "\n\nКуда сохранить документ?") {
			pickers++
		}
	}
	require.Equal(t, 1, pickers, "the choice is made once")
}

// Only a failure that another try can fix leaves «🧹 Очистить»; a file the
// reader cannot make sense of never offers a copy.
func TestInfoFlow_cleanFailuresOfferRetryOnlyWhereItHelps(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		data  []byte
		setup func(h *convHarness)
		text  string
		retry bool
	}{
		{"download fails", fixtureFile(t, "gps.jpg"), func(h *convHarness) { h.failDownloads = true }, converter.TextConvertDownloadFailed, true},
		{"unreadable file", []byte("\xFF\xD8\xFF\xE0 not a picture"), func(*convHarness) {}, converter.TextInfoUnreadable, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newConvHarness(t)
			seedFile(h, "image/jpeg", "a", tt.data)
			tt.setup(h)

			h.bot.ProcessUpdate(infoCtx(t), callbackOn("conv:cl:"+string(infoDocID), infoMsg))

			require.Equal(t, tt.text, h.lastShown())
			last := h.editMarkups[len(h.editMarkups)-1]
			require.Equal(t, tt.retry, strings.Contains(last, "conv:cl:"), last)
			require.NotContains(t, last, "conv:kc:")
			require.NotContains(t, last, "conv:ko:")
			require.Empty(t, h.docs, "no copy")
			require.Empty(t, h.repo.Events)
		})
	}
}

// A cleaned PDF says what was checked and never calls the copy free of metadata.
func TestInfoFlow_cleanedPDFCaptionStatesItsScope(t *testing.T) {
	t.Parallel()
	h := newConvHarness(t)
	seedFile(h, "application/pdf", "Договор", fixtureFile(t, "word.pdf"))

	cleanFile(t, h)

	caption := h.docs[0].caption
	require.Contains(t, caption, "Проверил копию — не нашёл: свойства документа, XMP документа и страниц.")
	require.Contains(t, caption, "Может остаться: аннотации, вложенные файлы")
	require.NotContains(t, caption, "чист")
	require.LessOrEqual(t, len(utf16.Encode([]rune(caption))), 1024)
}
