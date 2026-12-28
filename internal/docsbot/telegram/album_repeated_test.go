package telegram_test

import (
	"errors"
	"fmt"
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
)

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
