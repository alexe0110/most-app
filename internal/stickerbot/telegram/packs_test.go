package telegram_test

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/tg"
	"github.com/alexe0110/most-app/internal/stickerbot"
)

const (
	prevPage = "⬅️ Назад"
	nextPage = "Дальше ➡️"
)

// seedPacks stores n packs of the user's, all created at once; the last
// sticker pack is current.
func (e *env) seedPacks(kind stickerbot.Kind, n int) []stickerbot.PackID {
	e.t.Helper()
	out := make([]stickerbot.PackID, n)
	for i := range out {
		p, err := e.repo.CreatePack(e.t.Context(), stickerbot.NewPack{
			User: userID, Kind: kind, Name: fmt.Sprintf("%s-%d", kind, i), Title: fmt.Sprintf("Пак %d", i), Count: 1,
		})
		require.NoError(e.t, err)
		out[i] = p.ID
	}
	return out
}

// named returns the data of the button with this text, "" if there is none.
func (c call) named(t *testing.T, text string) string {
	t.Helper()
	for _, row := range c.markup(t).InlineKeyboard {
		for _, b := range row {
			if b.Text == text {
				return b.CallbackData
			}
		}
	}
	return ""
}

// packButtons lists the pack buttons of a list page, as data and as texts.
func (c call) packButtons(t *testing.T) (data, texts []string) {
	t.Helper()
	for _, row := range c.markup(t).InlineKeyboard {
		if b := row[0]; strings.HasPrefix(b.CallbackData, "st:p:") {
			data, texts = append(data, b.CallbackData), append(texts, b.Text)
		}
	}
	return data, texts
}

// walk turns pages by the button named turn until there is none, and counts
// how many times each pack was seen.
func (e *env) walk(turn string) (seen map[string]int, pages int) {
	e.t.Helper()
	seen = map[string]int{}
	for {
		pages++
		page := e.api.lastText(e.t)
		_, texts := page.packButtons(e.t)
		for _, text := range texts {
			seen[text]++
		}
		data := page.named(e.t, turn)
		if data == "" {
			return seen, pages
		}
		e.press(data)
	}
}

func TestPacks_walkBothKinds(t *testing.T) {
	e := defaultEnv(t)
	stickers := e.seedPacks(stickerbot.KindStickers, 25)
	e.seedPacks(stickerbot.KindMosaic, 30)
	require.NoError(t, e.repo.SetCurrentPack(t.Context(), userID, stickers[3]))
	wantStickers, wantMosaics := map[string]int{"✅ Пак 3": 3}, map[string]int{}
	for i := range 25 {
		if i != 3 {
			wantStickers[fmt.Sprintf("📦 Пак %d", i)] = 1
		}
	}
	for i := range 30 {
		wantMosaics[fmt.Sprintf("🧩 Пак %d", i)] = 1
	}

	e.text("/packs")
	first := e.api.lastText(t)
	require.Contains(t, first.form["text"], "отмечен ✅")
	require.Equal(t, "✅ Пак 3", first.markup(t).InlineKeyboard[0][0].Text)
	require.Empty(t, first.named(t, prevPage))
	for _, turn := range []string{nextPage, prevPage} {
		seen, pages := e.walk(turn)
		require.Equal(t, 3, pages, turn)
		require.Equal(t, wantStickers, seen, turn)
	}

	e.press(e.api.lastText(t).named(t, "🧩 Мозаики"))
	require.Contains(t, e.api.lastText(t).form["text"], "Твои мозаики")
	for _, turn := range []string{nextPage, prevPage} {
		seen, pages := e.walk(turn)
		require.Equal(t, 4, pages, turn)
		require.Equal(t, wantMosaics, seen, turn)
	}
	e.press(e.api.lastText(t).named(t, "📦 Стикер-паки"))
	require.Equal(t, "✅ Пак 3", e.api.lastText(t).markup(t).InlineKeyboard[0][0].Text)
}

func TestPacks_listText(t *testing.T) {
	tests := []struct {
		name              string
		stickers, mosaics int
		noCurrent         bool
		press             string
		want              string
		wantButtons       int
	}{
		{"no packs", 0, 0, false, "st:list", "Паков пока нет", 0},
		{"no packs, mosaics", 0, 0, false, "st:list:m1", "Паков пока нет", 0},
		{"no packs, an old later page", 0, 0, false, "st:list:s3", "Паков пока нет", 0},
		{"only mosaics", 0, 1, false, "st:list", "Стикер-паков пока нет", 1},
		{"no mosaics", 1, 0, false, "st:list:m1", "Мозаик пока нет", 1},
		{"no current pack", 2, 0, true, "st:list", "Текущего нет: следующий стикер начнёт новый пак", 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := defaultEnv(t)
			packs := e.seedPacks(stickerbot.KindStickers, tt.stickers)
			e.seedPacks(stickerbot.KindMosaic, tt.mosaics)
			if tt.noCurrent {
				require.NoError(t, e.repo.DeletePack(t.Context(), userID, packs[len(packs)-1]))
			}
			e.press(tt.press)
			list := e.api.lastText(t)
			require.Contains(t, list.form["text"], tt.want)
			require.Len(t, list.data(t), tt.wantButtons)
		})
	}
}

// Every screen of a pack leads back to the page of the list it was opened from;
// buttons sent before pages existed lead to the first one.
func TestPacks_backToTheirPage(t *testing.T) {
	origins := []struct{ name, suffix, want string }{
		{"page of stickers", ":s3", "st:list:s3"},
		{"page of mosaics", ":m2", "st:list:m2"},
		{"old button", "", "st:list:s1"},
	}
	actions := []struct {
		name, prefix string
		gone         bool
		want         string
	}{
		{"open", "st:p:", false, "📦 «Пак 0»"},
		{"make current", "st:cur:", false, "Теперь новые стикеры"},
		{"remove", "st:rmy:", false, "Удалил пак"},
		{"gone", "st:p:", true, "Не нашёл этот пак"},
	}
	for _, from := range origins {
		for _, a := range actions {
			t.Run(from.name+"/"+a.name, func(t *testing.T) {
				e := defaultEnv(t)
				id := e.seedPacks(stickerbot.KindStickers, 2)[0]
				if a.gone {
					require.NoError(t, e.repo.DeletePack(t.Context(), userID, id))
				}
				e.press(a.prefix + string(id) + from.suffix)
				screen := e.api.lastText(t)
				require.Contains(t, screen.form["text"], a.want)
				require.Equal(t, from.want, screen.named(t, "⬅️ К списку"))
			})
		}
		t.Run(from.name+"/cancel removal", func(t *testing.T) {
			e := defaultEnv(t)
			id := e.seedPacks(stickerbot.KindStickers, 2)[0]
			e.press("st:rm:" + string(id) + from.suffix)
			e.press(e.api.lastText(t).named(t, "Отмена"))
			require.Equal(t, from.want, e.api.lastText(t).named(t, "⬅️ К списку"))
			require.Len(t, e.repo.Live(userID), 2)
		})
	}
}

func TestPacks_switchCurrentOnLaterPage(t *testing.T) {
	e := defaultEnv(t)
	e.seedPacks(stickerbot.KindStickers, 25)
	e.press("st:list:s3")
	data, _ := e.api.lastText(t).packButtons(t)
	last := data[len(data)-1]

	e.press(last)
	e.press(e.api.lastText(t).named(t, "✅ Сделать текущим"))
	e.press(e.api.lastText(t).named(t, "⬅️ К списку"))

	list := e.api.lastText(t)
	after, _ := list.packButtons(t)
	require.Equal(t, last, after[0], "pinned")
	require.NotContains(t, after[1:], last)
	require.NotEmpty(t, list.named(t, prevPage))
	e.press("st:list:s1")
	seen, _ := e.walk(nextPage)
	require.Len(t, seen, 25, "the former current pack is listed with the others")
}

func TestPacks_deleteLastRowOfLastPage(t *testing.T) {
	for _, tt := range []struct {
		name  string
		kind  stickerbot.Kind
		packs int
		page  string
	}{
		{"stickers", stickerbot.KindStickers, 1 + 2*stickerbot.PacksPerPage + 1, "st:list:s3"},
		{"mosaics", stickerbot.KindMosaic, 2*stickerbot.PacksPerPage + 1, "st:list:m3"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			e := defaultEnv(t)
			e.seedPacks(tt.kind, tt.packs)
			e.press(tt.page)
			data, _ := e.api.lastText(t).packButtons(t)
			e.press(data[len(data)-1])
			e.press(e.api.lastText(t).named(t, "🗑 Удалить пак"))
			e.press(e.api.lastText(t).named(t, "🗑 Да, удалить"))
			require.Len(t, e.repo.Live(userID), tt.packs-1)
			e.press(e.api.lastText(t).named(t, "⬅️ К списку"))

			list := e.api.lastText(t)
			data, _ = list.packButtons(t)
			require.GreaterOrEqual(t, len(data), stickerbot.PacksPerPage)
			require.Equal(t, tt.page[:len(tt.page)-1]+"1", list.named(t, prevPage), "the second page")
			require.Empty(t, list.named(t, nextPage))
		})
	}
}

// The pages shrink as packs go: a page left with the pinned pack alone, the
// current pack deleted from a later page, no sticker packs, no packs at all.
func TestPacks_deleteDownToNothing(t *testing.T) {
	e := defaultEnv(t)
	stickers := e.seedPacks(stickerbot.KindStickers, 2+stickerbot.PacksPerPage)
	mosaic := e.seedPacks(stickerbot.KindMosaic, 1)[0]
	current := stickers[len(stickers)-1]
	remove := func(id stickerbot.PackID, from string) call {
		t.Helper()
		e.press("st:rm:" + string(id) + from)
		e.press(e.api.lastText(t).named(t, "🗑 Да, удалить"))
		e.press(e.api.lastText(t).named(t, "⬅️ К списку"))
		return e.api.lastText(t)
	}

	list := remove(current, ":s2")
	require.Contains(t, list.form["text"], "Текущего нет")
	data, _ := list.packButtons(t)
	require.Equal(t, []string{"st:p:" + string(stickers[0]) + ":s2"}, data, "the page stays")

	list = remove(stickers[0], ":s2")
	data, _ = list.packButtons(t)
	require.Len(t, data, stickerbot.PacksPerPage)
	require.Empty(t, list.named(t, prevPage))
	require.Empty(t, list.named(t, nextPage))

	e.press("st:cur:" + string(stickers[1]) + ":s1")
	for _, id := range stickers[2 : len(stickers)-1] {
		remove(id, ":s1")
	}
	list = e.api.lastText(t)
	data, texts := list.packButtons(t)
	require.Equal(t, []string{"st:p:" + string(stickers[1]) + ":s1"}, data, "the pinned pack alone")
	require.Equal(t, []string{"✅ Пак 1"}, texts)

	list = remove(stickers[1], ":s1")
	require.Contains(t, list.form["text"], "Стикер-паков пока нет")
	require.Equal(t, []string{"st:list:m1"}, list.data(t))

	list = remove(mosaic, ":m1")
	require.Contains(t, list.form["text"], "Паков пока нет")
	require.Empty(t, list.data(t))
	e.text("/packs")
	require.Empty(t, e.api.last(t, "sendMessage").form["reply_markup"])
}

// Buttons of a list sent before the user wiped their data show nothing of it.
func TestPacks_oldPageAfterDataDeleted(t *testing.T) {
	e := defaultEnv(t)
	id := e.seedPacks(stickerbot.KindStickers, 20)[0]
	e.press("st:list:s2")
	next := e.api.lastText(t).named(t, nextPage)
	require.NoError(t, e.repo.DeleteUserData(t.Context(), userID))

	e.press(next)
	require.Contains(t, e.api.lastText(t).form["text"], "Паков пока нет")
	require.Empty(t, e.api.lastText(t).data(t))
	e.press("st:p:" + string(id) + ":s2")
	require.Contains(t, e.api.lastText(t).form["text"], "Не нашёл этот пак")
}

// A repeated tap neither acts twice nor sends a second message.
func TestPacks_doubleTap(t *testing.T) {
	notModified := answer{code: http.StatusBadRequest, desc: "Bad Request: message is not modified"}
	t.Run("same page", func(t *testing.T) {
		e := defaultEnv(t)
		e.seedPacks(stickerbot.KindStickers, 10)
		e.press("st:list:s2")
		e.api.script("editMessageText", notModified)
		e.press("st:list:s2")
		require.Empty(t, e.api.all("sendMessage"), "no second copy of the list")
	})
	t.Run("make current", func(t *testing.T) {
		e := defaultEnv(t)
		id := e.seedPacks(stickerbot.KindStickers, 2)[0]
		e.press("st:cur:" + string(id) + ":s1")
		e.api.script("editMessageText", notModified)
		e.press("st:cur:" + string(id) + ":s1")
		require.Empty(t, e.api.all("sendMessage"))
		p, err := e.repo.CurrentPack(t.Context(), userID)
		require.NoError(t, err)
		require.Equal(t, id, p.ID)
	})
	t.Run("remove yes", func(t *testing.T) {
		e := defaultEnv(t)
		id := e.seedPacks(stickerbot.KindStickers, 2)[0]
		e.press("st:rmy:" + string(id) + ":s1")
		e.press("st:rmy:" + string(id) + ":s1")
		require.Equal(t, 1, e.repo.Count("DeletePack"))
		require.Len(t, e.repo.Live(userID), 1)
		require.Contains(t, e.api.lastText(t).form["text"], "Не нашёл этот пак")
		require.Equal(t, "st:list:s1", e.api.lastText(t).named(t, "⬅️ К списку"))
	})
}

func TestPacks_garbagePackID(t *testing.T) {
	for _, id := range []string{"", "nope", "../x", "<b>\x00", strings.Repeat("9", 40)} {
		for _, prefix := range []string{"st:p:", "st:cur:", "st:rm:", "st:rmy:", "st:rn:", "st:cv:"} {
			t.Run(prefix+id, func(t *testing.T) {
				e := defaultEnv(t)
				e.seedPacks(stickerbot.KindStickers, 2)
				before := e.repo.Live(userID)
				e.press(prefix + id + ":s2")
				require.Contains(t, e.api.lastText(t).form["text"], "Не нашёл этот пак")
				require.Equal(t, "st:list:s2", e.api.lastText(t).named(t, "⬅️ К списку"))
				require.Equal(t, before, e.repo.Live(userID))
			})
		}
	}
}

// The longest title, all emoji, is cut on a character, never inside one.
func TestPacks_longEmojiTitle(t *testing.T) {
	e := defaultEnv(t)
	_, err := e.repo.CreatePack(t.Context(), stickerbot.NewPack{
		User: userID, Kind: stickerbot.KindStickers, Name: "long", Title: strings.Repeat("😎", stickerbot.MaxTitleLen), Count: 1,
	})
	require.NoError(t, err)
	e.text("/packs")
	_, texts := e.api.lastText(t).packButtons(t)
	require.Equal(t, []string{"✅ " + strings.Repeat("😎", 22) + "…"}, texts)
}

func TestPacks_listReadFails(t *testing.T) {
	for _, method := range []string{"CountPacks", "Packs", "CurrentPack"} {
		t.Run(method, func(t *testing.T) {
			e := defaultEnv(t)
			e.seedPacks(stickerbot.KindStickers, 10)
			e.repo.Fail(method, errors.New("db down"))
			e.press("st:list:s2")
			require.Contains(t, e.api.lastText(t).form["text"], "Что-то пошло не так")
			e.repo.Fail(method, nil)
			e.press(e.api.lastText(t).button(t, "st:list:s2"))
			require.Contains(t, e.api.lastText(t).form["text"], "Твои стикер-паки")
		})
	}
}

// Malformed data and another user's taps do nothing to a pack.
func TestPacks_refusedButtons(t *testing.T) {
	for _, prefix := range []string{"st:p:", "st:cur:", "st:rm:", "st:rmy:", "st:rn:", "st:cv:", "st:cvr:"} {
		for _, suffix := range []string{":", ":s", ":s0", ":m-1", ":x1", ":s1:s1", ":s99999999999999999999"} {
			t.Run("malformed "+prefix+suffix, func(t *testing.T) {
				e := defaultEnv(t)
				id := e.seedPacks(stickerbot.KindStickers, 2)[0]
				before := e.repo.Live(userID)
				e.press(prefix + string(id) + suffix)
				require.Contains(t, e.lastToast(), "недоступно")
				require.Empty(t, e.api.all("editMessageText"))
				require.Equal(t, before, e.repo.Live(userID))
			})
		}
		t.Run("stranger "+prefix, func(t *testing.T) {
			e := defaultEnv(t)
			id := e.seedPacks(stickerbot.KindStickers, 2)[0]
			before := e.repo.Live(userID)
			ctx := tg.ContextWithUserID(t.Context(), "user-2")
			e.b.ProcessUpdate(ctx, strangerPress(prefix+string(id)+":s1"))
			require.Contains(t, e.api.lastText(t).form["text"], "Не нашёл этот пак")
			require.Equal(t, before, e.repo.Live(userID))
			e.b.ProcessUpdate(ctx, strangerPress("st:list:s1"))
			require.Contains(t, e.api.lastText(t).form["text"], "Паков пока нет")
		})
	}
}
