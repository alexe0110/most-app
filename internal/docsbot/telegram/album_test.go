package telegram_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/docsbottest"
	"github.com/alexe0110/most-app/internal/docsbot/telegram"
	"github.com/alexe0110/most-app/internal/platform/tg"
)

// waits ends every question about a file that is not saved yet.
const waits = "\nЖду выбора 24\u00a0часа, потом удалю из бота."

func albumPhoto(group, uniqueID string) *models.Update {
	return &models.Update{Message: &models.Message{
		From:         &models.User{ID: 100},
		Chat:         models.Chat{ID: 100, Type: models.ChatTypePrivate},
		MediaGroupID: group,
		Photo:        []models.PhotoSize{{FileID: "f-" + uniqueID, FileUniqueID: uniqueID, FileSize: 1000}},
	}}
}

func albumBot(t *testing.T, storage docsbottest.FakeStorage) (*docsbottest.FakeTimer, func(*models.Update), *capture, *docsbottest.FakeRepo) {
	t.Helper()
	ft := &docsbottest.FakeTimer{}
	b, sent, repo := newBotOpts(t, slog.New(slog.DiscardHandler), storage, telegram.WithAlbumTimer(ft.After))
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	send := func(u *models.Update) { b.ProcessUpdate(ctx, u) }
	return ft, send, sent, repo
}

// pendingCount counts pending documents of the test album "alb".
func pendingCount(repo *docsbottest.FakeRepo) int {
	n := 0
	for _, d := range repo.Docs {
		if d.MediaGroupID == "alb" && d.Status == docsbot.StatusPending {
			n++
		}
	}
	return n
}

func TestAlbum_threePhotosThreeDocsOnePicker(t *testing.T) {
	ft, send, sent, repo := albumBot(t, docsbottest.FakeStorage{})

	for _, uid := range []string{"p1", "p2", "p3"} {
		send(albumPhoto("alb", uid))
	}
	require.Equal(t, 3, pendingCount(repo), "each photo is its own document")
	require.Empty(t, sent.texts, "no picker before the debounce elapses")

	ft.Fire()

	// An all-image album first offers one PDF or separate documents.
	require.Len(t, sent.texts, 1, "exactly one message for the album: %q", sent.texts)
	require.Equal(t, "🖼️ <b>3 фотографии</b>\n\nСобрать фото в один PDF или сохранить каждое как отдельный документ?"+waits, telegram.Glyphs(sent.texts[0]))
	require.Equal(t, []string{"Собрать в один PDF", "Сохранить по отдельности"}, telegram.Labels(t, sent.markups[0]))
	require.Contains(t, sent.markups[0], "conv:alb:")

	pick := regexp.MustCompile(`d:gpk:[^"]+`).FindString(sent.markups[0])
	send(dataCallback(pick))

	require.Equal(t, "🖼️ <b>Куда сохранить фотографии?</b>"+waits, telegram.Glyphs(last(sent.edits)))
	require.Equal(t, "📥 "+telegram.BtnToInbox, telegram.Labels(t, last(sent.editMarkups))[0])
	require.Equal(t, 3, pendingCount(repo), "nothing is saved before the category is chosen")
}

func TestAlbum_callbackDataFitsTelegramLimit(t *testing.T) {
	ft, send, sent, _ := albumBot(t, docsbottest.FakeStorage{})
	send(albumPhoto("alb", "p1"))
	ft.Fire()

	for _, cat := range docsbot.AllCategories {
		// The real ids are 36-char UUIDs; the longest slug is the worst case.
		data := "d:ga:" + docsbottest.TestUserID + ":" + string(cat)
		require.LessOrEqual(t, len(data), 64, data)
	}
	require.True(t, strings.Contains(sent.markups[0], "d:ga:"))
}

func TestAlbum_withDuplicateReportsCount(t *testing.T) {
	ft, send, sent, repo := albumBot(t, docsbottest.FakeStorage{})
	repo.Seed(docsbot.Document{
		UserID: docsbottest.TestUserID, Status: docsbot.StatusSaved, Kind: docsbot.KindPhoto, Category: docsbot.CatOther,
		TgFileID: "f-p2", TgFileUniqueID: "p2", BackupStatus: docsbot.BackupNone,
	})

	for _, uid := range []string{"p1", "p2", "p3"} {
		send(albumPhoto("alb", uid))
	}
	ft.Fire()

	require.Equal(t, 2, pendingCount(repo), "the duplicate creates no document")
	require.Len(t, sent.texts, 1)
	require.Contains(t, sent.texts[0], "2 фотографии") // the PDF choice replaces the picker
	require.Contains(t, sent.texts[0], fmt.Sprintf(telegram.TextAlbumDuplicates, 1))
}

func TestAlbum_pickerSavesWholeAlbum(t *testing.T) {
	for cat, want := range map[docsbot.Category]string{
		docsbot.CatReceipts: "<b>Сохранил 3 фото в категории «Чеки и гарантии».</b>",
		docsbot.CatInbox:    "<b>Сохранил 3 фото во «Входящие».</b>",
	} {
		t.Run(string(cat), func(t *testing.T) {
			ft, send, sent, repo := albumBot(t, docsbottest.FakeStorage{})
			var first docsbot.DocumentID
			for _, uid := range []string{"p1", "p2", "p3"} {
				send(albumPhoto("alb", uid))
			}
			ft.Fire()
			for id, d := range repo.Docs {
				if d.TgFileUniqueID == "p1" {
					first = id
				}
			}
			require.NotEmpty(t, first)

			send(dataCallback("d:ga:" + string(first) + ":" + string(cat)))

			require.Zero(t, pendingCount(repo))
			saved := repo.SavedFor(docsbottest.TestUserID)
			require.Len(t, saved, 3)
			for _, d := range saved {
				require.Equal(t, cat, d.Category)
			}
			require.Equal(t, want, last(sent.edits))
			require.Equal(t, []string{telegram.BtnMyDocs}, telegram.Labels(t, last(sent.editMarkups)))
		})
	}
}

func TestAlbum_twoAlbumsGetTwoPickers(t *testing.T) {
	ft, send, sent, _ := albumBot(t, docsbottest.FakeStorage{})
	send(albumPhoto("a", "a1"))
	send(albumPhoto("b", "b1"))
	ft.Fire()
	require.Len(t, sent.texts, 2)
}

// An album says what is new, what was saved before and what was refused; the
// reason of a refusal is a message of its own, sent once.
func TestAlbum_partsAreToldApart(t *testing.T) {
	const (
		photosOrPDF = "\n\nСобрать фото в один PDF или сохранить каждое как отдельный документ?" + waits
		newOrPDF    = "\n\nСобрать новые фото в один PDF или сохранить каждое как отдельный документ? Уже сохранённые в PDF не войдут." + waits
		photos      = "\n\nКуда сохранить фотографии?" + waits
		files       = "\n\nКуда сохранить файлы?" + waits
		refusal     = "Этот файл я не сохранил: сначала выбери категорию для файлов выше. Потом пришли его ещё раз."
	)
	tests := []struct {
		name    string
		pending int      // documents waiting for a category before the album, 20 at most
		broken  []string // files the database fails to store
		send    []*models.Update
		want    []string
		offer   bool // one PDF is offered
	}{
		{"photos, one saved before", 0, nil, []*models.Update{albumPhoto("alb", "p1"), albumPhoto("alb", "saved"), albumPhoto("alb", "p2")},
			[]string{"🖼️ <b>2 фотографии</b>\n\nУже есть в твоих документах: 1" + newOrPDF}, true},
		{"a photo sent twice in the album is one", 0, nil, []*models.Update{albumPhoto("alb", "p1"), albumPhoto("alb", "p1"), albumPhoto("alb", "p2")},
			[]string{"🖼️ <b>2 фотографии</b>" + photosOrPDF}, true},
		{"the same photo twice makes no album", 0, nil, []*models.Update{albumPhoto("alb", "p1"), albumPhoto("alb", "p1")},
			[]string{"🖼️ <b>Фото</b>\n1\u00a0КБ\n\nКуда сохранить документ?" + waits}, false},
		{"photos and a document", 0, nil, []*models.Update{albumPhoto("alb", "p1"), albumDocument("d1", "scan.pdf")},
			[]string{"📄 <b>2 файла</b>" + files}, false},
		{"one new file is named", 0, nil, []*models.Update{albumDocument("d1", "Полис.pdf"), albumPhoto("alb", "saved")},
			[]string{"📄 <b>Полис.pdf</b>\n1\u00a0КБ\n\nУже есть в твоих документах: 1\n\nКуда сохранить документ?" + waits}, false},
		{"photos, one refused: no PDF of a part", 18, nil, []*models.Update{albumPhoto("alb", "p1"), albumPhoto("alb", "p2"), albumPhoto("alb", "p3")},
			[]string{"🖼️ <b>2 фотографии</b>\n\nНе принял: 1" + photos, refusal}, false},
		{"new, saved and refused", 18, nil, []*models.Update{albumPhoto("alb", "p1"), albumDocument("d1", "a.pdf"), albumPhoto("alb", "saved"), albumPhoto("alb", "p2"), albumPhoto("alb", "p3")},
			[]string{"📄 <b>2 файла</b>\n\nУже есть в твоих документах: 1\nНе принял: 2" + files, refusal}, false},
		{"saved and refused", 20, nil, []*models.Update{albumPhoto("alb", "saved"), albumPhoto("alb", "p1")},
			[]string{"Уже есть в твоих документах: 1\nНе принял: 1", refusal}, false},
		{"all refused", 20, nil, []*models.Update{albumPhoto("alb", "p1"), albumPhoto("alb", "p2"), albumPhoto("alb", "p3")},
			[]string{refusal}, false},
		{"one lost to an error: told once, no PDF of a part", 0, []string{"p2"}, []*models.Update{albumPhoto("alb", "p1"), albumPhoto("alb", "p2"), albumPhoto("alb", "p3")},
			[]string{"🖼️ <b>2 фотографии</b>\n\nНе сохранил из-за сбоя: 1. Пришли альбом ещё раз." + photos}, false},
		{"all lost to an error", 0, []string{"p1", "p2"}, []*models.Update{albumPhoto("alb", "p1"), albumPhoto("alb", "p2")},
			[]string{"Не сохранил из-за сбоя: 2. Пришли альбом ещё раз."}, false},
		{"saved, refused and lost", 19, []string{"p2"}, []*models.Update{albumPhoto("alb", "saved"), albumPhoto("alb", "p1"), albumPhoto("alb", "p2"), albumPhoto("alb", "p3")},
			[]string{"🖼️ <b>Фото</b>\n1\u00a0КБ\n\nУже есть в твоих документах: 1\nНе принял: 1\nНе сохранил из-за сбоя: 1. Пришли альбом ещё раз.\n\nКуда сохранить документ?" + waits, refusal}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ft, send, sent, repo := albumBot(t, docsbottest.FakeStorage{})
			seedPassport(repo, "Паспорт", "saved")
			for i := range tt.pending {
				repo.Seed(docsbot.Document{UserID: docsbottest.TestUserID, Status: docsbot.StatusPending, TgFileUniqueID: fmt.Sprintf("old%d", i), CreatedAt: time.Now().Add(-time.Hour)})
			}
			repo.AdmitErrs = map[string]error{}
			for _, uid := range tt.broken {
				repo.AdmitErrs[uid] = errors.New("db down")
			}

			for _, u := range tt.send {
				send(u)
			}
			ft.Fire()

			var got []string
			for _, text := range sent.texts {
				got = append(got, telegram.Glyphs(text))
			}
			require.Equal(t, tt.want, got)
			require.Equal(t, tt.offer, strings.Contains(sent.markups[0], "conv:alb:"))
			require.Equal(t, len(tt.broken) == len(tt.send), strings.Contains(sent.markups[0], "d:fb:e:receive_document:"), "with nothing to choose, the button reports the problem")
		})
	}
}

// Whatever was sent before and still waits, the picker speaks of exactly what its
// button saves, every earlier picker keeps working, and no press saves twice.
func TestAlbum_filesSentAgain(t *testing.T) {
	single := func(uid string) *models.Update { return albumPhoto("", uid) }
	const (
		photosOrPDF = "\n\nСобрать фото в один PDF или сохранить каждое как отдельный документ?" + waits
		photos      = "\n\nКуда сохранить фотографии?" + waits
	)
	tests := []struct {
		name  string
		first []*models.Update
		again []*models.Update
		want  []string // the messages about the files sent again
		offer bool     // one PDF is offered
		saves int      // by the last picker
	}{
		{"three photos, then as an album", []*models.Update{single("p1"), single("p2"), single("p3")},
			[]*models.Update{albumPhoto("alb", "p1"), albumPhoto("alb", "p2"), albumPhoto("alb", "p3")},
			[]string{"🖼️ <b>3 фотографии</b>" + photosOrPDF}, true, 3},
		{"ten new photos", nil, tenPhotos(),
			[]string{"🖼️ <b>10 фотографий</b>" + photosOrPDF}, true, 10},
		{"the same album", []*models.Update{albumPhoto("a", "p1"), albumPhoto("a", "p2")}, []*models.Update{albumPhoto("alb", "p1"), albumPhoto("alb", "p2")},
			[]string{"🖼️ <b>2 фотографии</b>" + photosOrPDF}, true, 2},
		// The PDF would lack p1 and p2, and the picker has to save them.
		{"albums overlap", []*models.Update{albumPhoto("a", "p1"), albumPhoto("a", "p2"), albumPhoto("a", "p3")},
			[]*models.Update{albumPhoto("alb", "p3"), albumPhoto("alb", "p4")},
			[]string{"🖼️ <b>4 фотографии</b>" + photos}, false, 4},
		{"one photo of an album in another", []*models.Update{albumPhoto("a", "p1"), albumPhoto("a", "p2")}, []*models.Update{albumPhoto("alb", "p1"), albumDocument("d1", "scan.pdf")},
			[]string{"📄 <b>3 файла</b>\n\nКуда сохранить файлы?" + waits}, false, 3},
		{"one photo of an album alone", []*models.Update{albumPhoto("a", "p1"), albumPhoto("a", "p2")}, []*models.Update{single("p1")},
			[]string{"🖼️ <b>Фото</b>\n1\u00a0КБ\n\nКуда сохранить документ?" + waits}, false, 1},
		// Both albums are still being collected: only the newer one has files left to ask about.
		{"an album taken over before its picker", nil, []*models.Update{albumPhoto("a", "p1"), albumPhoto("alb", "p1")},
			[]string{"🖼️ <b>Фото</b>\n1\u00a0КБ\n\nКуда сохранить документ?" + waits}, false, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ft, send, sent, repo := albumBot(t, docsbottest.FakeStorage{})
			for _, u := range tt.first {
				send(u)
			}
			ft.Fire()
			before := len(sent.texts)

			for _, u := range tt.again {
				send(u)
			}
			ft.Fire()

			var got []string
			for _, text := range sent.texts[before:] {
				got = append(got, telegram.Glyphs(text))
			}
			require.Equal(t, tt.want, got)
			require.Equal(t, tt.offer, strings.Contains(last(sent.markups), "conv:alb:"))
			press := func(markup, cat string) {
				id := regexp.MustCompile(`d:(cat|ga|gpk):([^:"]+)`).FindStringSubmatch(markup)
				action := id[1]
				if action == "gpk" { // the choice leads to the picker of the same document
					action = "ga"
				}
				send(dataCallback("d:" + action + ":" + id[2] + ":" + cat))
			}
			pickers := sent.snapshot(&sent.markups) // before the presses add messages
			press(last(pickers), "work")
			require.Len(t, repo.SavedFor(docsbottest.TestUserID), tt.saves)
			for _, markup := range slices.Concat(pickers, pickers) {
				press(markup, "other")
			}
			inWork := 0
			for _, d := range repo.Docs {
				require.Equal(t, docsbot.StatusSaved, d.Status, "every file could be saved")
				if d.Category == docsbot.CatWork {
					inWork++
				}
			}
			require.Equal(t, tt.saves, inWork, "a later press moves nothing")
		})
	}
}

func tenPhotos() []*models.Update {
	var out []*models.Update
	for i := range 10 {
		out = append(out, albumPhoto("alb", fmt.Sprintf("p%d", i)))
	}
	return out
}

// pickerData is the data of the «Работа» button of the picker in the last message.
func pickerData(sent *capture) string {
	m := regexp.MustCompile(`d:(ga|gpk):([^:"]+)`).FindStringSubmatch(last(sent.snapshot(&sent.markups)))
	return "d:ga:" + m[2] + ":" + string(docsbot.CatWork)
}

// categories counts the documents by the category they are in, "" while they wait.
func categories(repo *docsbottest.FakeRepo) map[docsbot.Category]int {
	n := map[docsbot.Category]int{}
	for _, d := range repo.Docs {
		n[d.Category]++
	}
	return n
}

// New photos, one that waits from an earlier album and a saved one: the question
// counts what its button saves, and the saved one stays where it was.
func TestAlbum_newPendingAndSavedTogether(t *testing.T) {
	ft, send, sent, repo := albumBot(t, docsbottest.FakeStorage{})
	seedPassport(repo, "Паспорт", "saved")
	send(albumPhoto("a", "p1"))
	send(albumPhoto("a", "p2"))
	ft.Fire()

	for _, uid := range []string{"p3", "saved", "p2"} {
		send(albumPhoto("alb", uid))
	}
	ft.Fire()

	text := telegram.Glyphs(last(sent.texts))
	require.Contains(t, text, "<b>3 фотографии</b>")
	require.Contains(t, text, fmt.Sprintf(telegram.TextAlbumDuplicates, 1))
	require.NotContains(t, last(sent.markups), "conv:alb:", "a PDF would leave one out")
	send(dataCallback(pickerData(sent)))
	require.Equal(t, "<b>Сохранил 3 фото в категории «Работа».</b>", last(sent.edits))
	require.Equal(t, map[docsbot.Category]int{docsbot.CatWork: 3, docsbot.CatPassport: 1}, categories(repo))
}

// The parts of one album can come in two bursts: the second question counts all
// that waits, and no PDF of a part is offered with it.
func TestAlbum_twoBursts(t *testing.T) {
	ft, send, sent, repo := albumBot(t, docsbottest.FakeStorage{})
	send(albumPhoto("alb", "p1"))
	send(albumPhoto("alb", "p2"))
	ft.Fire()
	send(albumPhoto("alb", "p3"))
	send(albumPhoto("alb", "p4"))
	ft.Fire()

	require.Len(t, sent.texts, 2)
	require.Contains(t, sent.texts[1], "4 фотографии")
	require.NotContains(t, sent.markups[1], "conv:alb:")
	send(dataCallback(pickerData(sent)))
	require.Equal(t, map[docsbot.Category]int{docsbot.CatWork: 4}, categories(repo))
}

// The category is chosen while the rest of the album is still arriving: it is saved
// with the others, the count says so and nothing is asked about it again.
func TestAlbum_categoryChosenWhileStillArriving(t *testing.T) {
	ft, send, sent, repo := albumBot(t, docsbottest.FakeStorage{})
	send(albumPhoto("alb", "p1"))
	send(albumPhoto("alb", "p2"))
	ft.Fire()
	send(albumPhoto("alb", "p3"))

	send(dataCallback(pickerData(sent)))
	said := len(sent.texts)
	ft.Fire()

	require.Equal(t, "<b>Сохранил 3 фото в категории «Работа».</b>", last(sent.edits))
	require.Len(t, sent.texts, said, "nothing is asked about the late photo")
	require.Equal(t, map[docsbot.Category]int{docsbot.CatWork: 3}, categories(repo))
}

// Two albums that arrive at once are asked about and saved apart.
func TestAlbum_interleavedAlbumsAreSavedApart(t *testing.T) {
	ft, send, sent, repo := albumBot(t, docsbottest.FakeStorage{})
	for _, p := range [][2]string{{"a", "a1"}, {"b", "b1"}, {"a", "a2"}, {"b", "b2"}, {"b", "b3"}} {
		send(albumPhoto(p[0], p[1]))
	}
	ft.Fire()

	require.Len(t, sent.texts, 2)
	send(dataCallback(pickerData(sent)))
	saved := categories(repo)[docsbot.CatWork]
	require.Contains(t, []int{2, 3}, saved)
	require.Equal(t, 5-saved, categories(repo)[""], "the other album still waits")
}

// The database does not say what waits: the picker speaks of what came, and one PDF,
// which must not leave anything out, is not offered.
func TestAlbum_unreadableAlbumStillGetsAPicker(t *testing.T) {
	ft, send, sent, repo := albumBot(t, docsbottest.FakeStorage{})
	repo.PendingAlbumErr = errors.New("db down")
	send(albumPhoto("alb", "p1"))
	send(albumPhoto("alb", "p2"))

	ft.Fire()

	require.Equal(t, "🖼️ <b>2 фотографии</b>\n\nКуда сохранить фотографии?"+waits, telegram.Glyphs(last(sent.texts)))
	repo.PendingAlbumErr = nil
	send(dataCallback(regexp.MustCompile(`d:ga:[^"]+:work`).FindString(last(sent.markups))))
	require.Len(t, repo.SavedFor(docsbottest.TestUserID), 2)
}

func TestUnsupportedMedia_repliesForEveryType(t *testing.T) {
	tests := []struct {
		name string
		msg  models.Message
	}{
		{"voice", models.Message{Voice: &models.Voice{FileID: "v"}}},
		{"video", models.Message{Video: &models.Video{FileID: "v"}}},
		{"video note", models.Message{VideoNote: &models.VideoNote{FileID: "v"}}},
		{"audio", models.Message{Audio: &models.Audio{FileID: "a"}}},
		{"sticker", models.Message{Sticker: &models.Sticker{FileID: "s"}}},
		{"animation", models.Message{Animation: &models.Animation{FileID: "g"}, Document: &models.Document{FileID: "g"}}},
		{"contact", models.Message{Contact: &models.Contact{PhoneNumber: "1"}}},
		{"location", models.Message{Location: &models.Location{Latitude: 1}}},
		{"poll", models.Message{Poll: &models.Poll{ID: "p"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, sent, repo := newBot(t)
			msg := tt.msg
			msg.From = &models.User{ID: 100}
			msg.Chat = models.Chat{ID: 100, Type: models.ChatTypePrivate}

			b.ProcessUpdate(tg.ContextWithUserID(t.Context(), docsbottest.TestUserID), &models.Update{Message: &msg})

			require.Equal(t, []string{telegram.TextUnsupported}, sent.texts)
			require.Empty(t, repo.Docs, "nothing is stored")
		})
	}
}

func TestReceive_limitRepliesAreRendered(t *testing.T) {
	tests := []struct {
		name  string
		seed  func(*docsbottest.FakeRepo)
		wants string
	}{
		{"too many pending", func(r *docsbottest.FakeRepo) {
			for i := range 20 {
				r.Seed(docsbot.Document{UserID: docsbottest.TestUserID, Status: docsbot.StatusPending, TgFileUniqueID: "o" + string(rune('a'+i)), CreatedAt: time.Now().Add(-time.Hour)})
			}
		}, "Этот файл я не сохранил: сначала выбери категорию"},
		{"rate limited", func(r *docsbottest.FakeRepo) {
			for i := range 30 {
				r.Seed(docsbot.Document{UserID: docsbottest.TestUserID, Status: docsbot.StatusSaved, TgFileUniqueID: "o" + string(rune('a'+i)), CreatedAt: time.Now()})
			}
		}, "Часть файлов я не сохранил"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, sent, repo := newBot(t)
			tt.seed(repo)
			before := len(repo.Docs)

			b.ProcessUpdate(tg.ContextWithUserID(t.Context(), docsbottest.TestUserID), &models.Update{Message: &models.Message{
				From:     &models.User{ID: 100},
				Chat:     models.Chat{ID: 100, Type: models.ChatTypePrivate},
				Document: &models.Document{FileID: "f", FileUniqueID: "new", FileName: "x.pdf"},
			}})

			require.Len(t, sent.texts, 1)
			require.Contains(t, sent.texts[0], tt.wants)
			require.Len(t, repo.Docs, before)
		})
	}
}

func TestChooseCategory_tooLargeStaysInTelegram(t *testing.T) {
	b, sent, repo := newBotWith(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{IsConnected: true, ExistsRes: true})
	doc := repo.Seed(docsbot.Document{
		UserID: docsbottest.TestUserID, Status: docsbot.StatusPending, Kind: docsbot.KindDocument,
		Title: "Видео.mp4", TgFileID: "f", TgFileUniqueID: "u", FileSize: docsbot.MaxDriveBytes + 1,
	})

	b.ProcessUpdate(tg.ContextWithUserID(t.Context(), docsbottest.TestUserID),
		dataCallback("d:cat:"+string(doc.ID)+":"+string(docsbot.CatOther)))

	require.Equal(t, docsbot.BackupTooLarge, repo.Docs[doc.ID].BackupStatus)
	require.True(t, has(sent.edits, fmt.Sprintf(telegram.TextStorageTooLarge, 20)), "edits %q", sent.edits)
}

// albumMessage gives an album element its message id.
func albumMessage(id int, u *models.Update) *models.Update {
	u.Message.ID = id
	return u
}

// captioned puts a caption on an album element, as Telegram does for one of them.
func captioned(u *models.Update, caption string) *models.Update {
	u.Message.Caption = caption
	return u
}

// albumTitles lists the titles of the pending documents of album "alb", in arrival order.
func albumTitles(repo *docsbottest.FakeRepo) []string {
	pending, _ := repo.PendingByMediaGroup(context.Background(), docsbottest.TestUserID, "alb")
	var titles []string
	for _, d := range pending {
		titles = append(titles, d.Title)
	}
	return titles
}

func TestAlbum_captionNamesEveryElement(t *testing.T) {
	tests := []struct {
		name string
		send []*models.Update
		want []string
	}{
		{
			"caption on a document, photos and documents mixed",
			[]*models.Update{
				albumPhoto("alb", "p1"),
				captioned(albumDocument("d1", "scan.pdf"), "\n Отпуск 2026\nвторая строка"),
				albumPhoto("alb", "p2"),
			},
			[]string{"Отпуск 2026 (1)", "Отпуск 2026 (2).pdf", "Отпуск 2026 (3)"},
		},
		{
			"caption on the first photo",
			[]*models.Update{captioned(albumPhoto("alb", "p1"), "Чеки"), albumPhoto("alb", "p2")},
			[]string{"Чеки (1)", "Чеки (2)"},
		},
		{
			"numbers follow the messages, not their arrival",
			[]*models.Update{albumMessage(13, albumPhoto("alb", "p3")), captioned(albumMessage(11, albumPhoto("alb", "p1")), "Чеки"), albumMessage(12, albumPhoto("alb", "p2"))},
			[]string{"Чеки (3)", "Чеки (1)", "Чеки (2)"},
		},
		{
			"no caption keeps the automatic titles",
			[]*models.Update{albumDocument("d1", "one.pdf"), albumDocument("d2", "two.pdf"), albumPhoto("alb", "p1")},
			[]string{"one.pdf", "two.pdf", ""},
		},
		{
			"whitespace caption is no caption",
			[]*models.Update{captioned(albumDocument("d1", "one.pdf"), " \n "), albumDocument("d2", "two.pdf")},
			[]string{"one.pdf", "two.pdf"},
		},
		{
			"a single captioned file has the plain caption, no number",
			[]*models.Update{captioned(albumPhoto("alb", "p1"), "Чек")},
			[]string{"Чек"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ft, send, sent, repo := albumBot(t, docsbottest.FakeStorage{})
			for _, u := range tt.send {
				send(u)
			}
			ft.Fire()

			require.Equal(t, tt.want, albumTitles(repo))
			require.NotEmpty(t, sent.texts, "the picker is sent")
		})
	}
}

func TestAlbum_captionIsNeverLogged(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	ft := &docsbottest.FakeTimer{}
	b, sent, repo := newBotOpts(t, log, docsbottest.FakeStorage{}, telegram.WithAlbumTimer(ft.After))
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)

	b.ProcessUpdate(ctx, captioned(albumPhoto("alb", "p1"), "СекретнаяПодпись"))
	b.ProcessUpdate(ctx, albumPhoto("alb", "p2"))
	ft.Fire()
	require.Equal(t, []string{"СекретнаяПодпись (1)", "СекретнаяПодпись (2)"}, albumTitles(repo))
	require.NotEmpty(t, sent.texts)

	// A failing numbering is logged without the caption and does not stop the picker.
	repo.NumberErr = errors.New("db down")
	b.ProcessUpdate(ctx, captioned(albumPhoto("alb2", "p3"), "СекретнаяПодпись"))
	b.ProcessUpdate(ctx, albumPhoto("alb2", "p4"))
	before := len(sent.texts)
	ft.Fire()
	require.Greater(t, len(sent.texts), before, "picker still sent")
	require.Contains(t, buf.String(), "title album")
	require.NotContains(t, buf.String(), "СекретнаяПодпись")
}

func albumDocument(uniqueID, name string) *models.Update {
	return &models.Update{Message: &models.Message{
		From:         &models.User{ID: 100},
		Chat:         models.Chat{ID: 100, Type: models.ChatTypePrivate},
		MediaGroupID: "alb",
		Document:     &models.Document{FileID: "f-" + uniqueID, FileUniqueID: uniqueID, FileName: name, FileSize: 1000},
	}}
}

func TestAlbum_allDuplicatesShowNoPicker(t *testing.T) {
	ft, send, sent, repo := albumBot(t, docsbottest.FakeStorage{})
	for _, uid := range []string{"p1", "p2"} {
		repo.Seed(docsbot.Document{
			UserID: docsbottest.TestUserID, Status: docsbot.StatusSaved, Kind: docsbot.KindPhoto, Category: docsbot.CatOther,
			TgFileID: "f-" + uid, TgFileUniqueID: uid, BackupStatus: docsbot.BackupNone,
		})
	}

	send(albumPhoto("alb", "p1"))
	send(albumPhoto("alb", "p2"))
	ft.Fire()

	require.Zero(t, pendingCount(repo))
	require.Len(t, sent.texts, 1, "one summary, no picker: %q", sent.texts)
	require.Contains(t, sent.texts[0], fmt.Sprintf(telegram.TextAlbumDuplicates, 2))
	require.NotContains(t, sent.markups[0], "d:ga:")
}

func TestAlbum_photosAndDocumentsGetOnePicker(t *testing.T) {
	ft, send, sent, repo := albumBot(t, docsbottest.FakeStorage{})

	send(albumPhoto("alb", "p1"))
	send(albumDocument("d1", "scan.pdf"))
	send(albumDocument("d2", "scan2.pdf"))
	ft.Fire()

	require.Equal(t, 3, pendingCount(repo))
	require.Len(t, sent.texts, 1)
	require.Contains(t, sent.markups[0], "d:ga:")
	require.Contains(t, sent.markups[0], telegram.BtnToInbox)
	require.Regexp(t, `d:ga:[^"]+:inbox`, sent.markups[0])
}

func TestAlbum_pickerAfterRestartStillSavesAlbum(t *testing.T) {
	// A fresh bot (no in-memory album state) with the album already in the DB:
	// the picker button alone must save every pending photo.
	_, send, _, repo := albumBot(t, docsbottest.FakeStorage{})
	var anchor docsbot.DocumentID
	for _, uid := range []string{"p1", "p2"} {
		d := repo.Seed(docsbot.Document{
			UserID: docsbottest.TestUserID, Status: docsbot.StatusPending, Kind: docsbot.KindPhoto, MediaGroupID: "alb",
			TgFileID: "f-" + uid, TgFileUniqueID: uid, CreatedAt: time.Now(),
		})
		anchor = d.ID
	}

	send(dataCallback("d:ga:" + string(anchor) + ":" + string(docsbot.CatReceipts)))

	require.Zero(t, pendingCount(repo))
	require.Len(t, repo.SavedFor(docsbottest.TestUserID), 2)
}

func TestAlbum_pickerDoubleTapOpensOneStatus(t *testing.T) {
	_, send, sent, repo := albumBot(t, docsbottest.FakeStorage{IsConnected: true, ExistsRes: true})
	var anchor docsbot.DocumentID
	for _, uid := range []string{"p1", "p2"} {
		d := repo.Seed(docsbot.Document{
			UserID: docsbottest.TestUserID, Status: docsbot.StatusPending, Kind: docsbot.KindPhoto, MediaGroupID: "alb",
			TgFileID: "f-" + uid, TgFileUniqueID: uid, CreatedAt: time.Now(),
		})
		anchor = d.ID
	}
	tap := onPicker(dataCallback("d:ga:" + string(anchor) + ":" + string(docsbot.CatReceipts)))

	send(tap)
	edits := len(sent.edits)
	send(tap)

	require.Len(t, repo.Status.Msgs, 1, "one status message for the album")
	require.Len(t, sent.edits, edits, "the batch is not redrawn by the second tap")
	require.Len(t, repo.SavedFor(docsbottest.TestUserID), 2)
}

// A second tap on an album picker, a different button included, changes nothing:
// the album stays where the first tap put it.
func TestAlbum_secondPickerTapKeepsFirstChoice(t *testing.T) {
	tests := []struct{ first, second docsbot.Category }{
		{docsbot.CatInbox, docsbot.CatReceipts},
		{docsbot.CatReceipts, docsbot.CatInbox},
		{docsbot.CatInbox, docsbot.CatInbox},
	}
	for _, tt := range tests {
		t.Run(string(tt.first)+" then "+string(tt.second), func(t *testing.T) {
			_, send, _, repo := albumBot(t, docsbottest.FakeStorage{IsConnected: true, ExistsRes: true})
			var anchor docsbot.DocumentID
			for _, uid := range []string{"p1", "p2"} {
				anchor = repo.Seed(docsbot.Document{
					UserID: docsbottest.TestUserID, Status: docsbot.StatusPending, Kind: docsbot.KindPhoto, MediaGroupID: "alb",
					TgFileID: "f-" + uid, TgFileUniqueID: uid, CreatedAt: time.Now(),
				}).ID
			}

			send(dataCallback("d:ga:" + string(anchor) + ":" + string(tt.first)))
			send(dataCallback("d:ga:" + string(anchor) + ":" + string(tt.second)))

			saved := repo.SavedFor(docsbottest.TestUserID)
			require.Len(t, saved, 2)
			for _, d := range saved {
				require.Equal(t, tt.first, d.Category)
			}
			require.Zero(t, pendingCount(repo))
		})
	}
}

// The pending cap (20 files) keeps an album below the plural boundary of 21.
func TestAlbum_textsAgreeWithTheCount(t *testing.T) {
	tests := []struct {
		n          int
		wantImages string // the "one PDF or file by file" offer of an all-image album
		wantFiles  string // the category picker of an album with a document in it
		wantSaved  string // the summary after saving the album
	}{
		{2, "2 фотографии", "2 файла", "2 документа"},
		{3, "3 фотографии", "3 файла", "3 документа"},
		{4, "4 фотографии", "4 файла", "4 документа"},
		{5, "5 фотографий", "5 файлов", "5 документов"},
		{11, "11 фотографий", "11 файлов", "11 документов"},
		{12, "12 фотографий", "12 файлов", "12 документов"},
		{20, "20 фотографий", "20 файлов", "20 документов"},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprint(tt.n), func(t *testing.T) {
			// Images only.
			ft, send, sent, _ := albumBot(t, docsbottest.FakeStorage{})
			for i := range tt.n {
				send(albumPhoto("alb", fmt.Sprintf("p%d", i)))
			}
			ft.Fire()
			require.Len(t, sent.texts, 1)
			require.True(t, strings.HasPrefix(telegram.Glyphs(sent.texts[0]), "🖼️ <b>"+tt.wantImages+"</b>\n"), sent.texts[0])

			// One document among the photos: no PDF offer, a plain category picker.
			ft, send, sent, repo := albumBot(t, docsbottest.FakeStorage{})
			for i := range tt.n - 1 {
				send(albumPhoto("alb", fmt.Sprintf("p%d", i)))
			}
			send(albumDocument("d1", "scan.pdf"))
			ft.Fire()
			require.Len(t, sent.texts, 1)
			require.True(t, strings.HasPrefix(telegram.Glyphs(sent.texts[0]), "📄 <b>"+tt.wantFiles+"</b>\n"), sent.texts[0])

			var anchor docsbot.DocumentID
			for id := range repo.Docs {
				anchor = id
				break
			}
			send(dataCallback("d:ga:" + string(anchor) + ":" + string(docsbot.CatReceipts)))
			require.Contains(t, sent.edits, "<b>Сохранил "+tt.wantSaved+" в категории «Чеки и гарантии».</b>")
		})
	}
}
