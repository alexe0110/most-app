package telegram_test

import (
	"context"
	"testing"

	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/admission"
	"github.com/alexe0110/most-app/internal/stickerbot"
	"github.com/alexe0110/most-app/internal/stickerbot/stickerbottest"
)

const (
	makeCover   = "🖼 Сделать обложкой"
	deleteIt    = "🗑 Удалить из пака"
	resetCover  = "Сбросить обложку"
	backToCard  = "⬅️ К паку"
	backToPacks = "⬅️ К списку"
)

// ownMosaic stores a mosaic of the user's with its set in Telegram.
func (e *env) ownMosaic(g stickerbot.Grid) stickerbot.Pack {
	e.t.Helper()
	const name = "e1_by_" + botName
	set := stickerbot.NewSet{User: userTg, Kind: stickerbot.KindMosaic, Name: name, Title: "Мозаика" + suffix}
	for range g.Tiles() {
		set.Stickers = append(set.Stickers, stickerbot.InputSticker{PNG: []byte("t"), Emoji: []string{"🧩"}})
	}
	require.NoError(e.t, e.sets.Create(e.t.Context(), set))
	p, err := e.repo.CreatePack(e.t.Context(), stickerbot.NewPack{
		User: userID, Kind: stickerbot.KindMosaic, Name: name, Title: set.Title, Count: g.Tiles(), Grid: g,
	})
	require.NoError(e.t, err)
	return p
}

// sendOwn sends the first sticker of the user's pack and returns the offer.
func (e *env) sendOwn(p stickerbot.Pack) call {
	e.t.Helper()
	first := e.sets.Set(p.Name).Stickers[0]
	e.sticker(models.Sticker{FileID: first.FileID, FileUniqueID: first.UniqueID, Emoji: "😎", SetName: p.Name})
	return e.api.lastText(e.t)
}

func TestCover_sticker(t *testing.T) {
	e := defaultEnv(t)
	card := e.ownPack()
	p := e.repo.Live(userID)[0]
	require.Len(t, e.api.last(t, "sendSticker").data(t), 1, "a new sticker has its undo button only")

	e.press(card.named(t, "🖼 Обложка"))
	screen := e.api.lastText(t)
	require.Contains(t, screen.form["text"], "Пришли сюда стикер из этого пака")
	require.Len(t, screen.data(t), 2)

	offer := e.sendOwn(p)
	e.press(offer.named(t, makeCover))
	require.Contains(t, e.api.lastText(t).form["text"], "Поменял обложку пака «Коты»")
	require.Len(t, e.sets.StickerCovers, 1)
	require.Equal(t, p.Name, e.sets.StickerCovers[0].Name)
	require.NotEmpty(t, e.sets.StickerCovers[0].PNG)

	for _, button := range []string{makeCover, deleteIt} {
		e.press(offer.named(t, button))
		require.Contains(t, e.lastToast(), "недоступно", button)
	}
	require.Len(t, e.sets.Set(p.Name).Stickers, 1, "the draft was used by the cover")

	e.press(screen.named(t, resetCover))
	done := e.api.lastText(t)
	require.Contains(t, done.form["text"], "Сбросил обложку")
	require.Equal(t, card.data(t), done.data(t), "the card is back, with the same page")
	require.Empty(t, e.sets.StickerCovers[1].PNG)
	require.Empty(t, e.sets.EmojiCovers)
	e.press(screen.named(t, backToCard))
	require.Equal(t, "st:list:s2", e.api.lastText(t).named(t, backToPacks))
}

func TestCover_deleteUsesTheSameDraft(t *testing.T) {
	e := defaultEnv(t)
	e.ownPack()
	e.photo("ph2", "🔥")
	offer := e.sendOwn(e.repo.Live(userID)[0])
	e.press(offer.named(t, deleteIt))
	require.Contains(t, e.api.lastText(t).form["text"], "Удалил стикер")
	e.press(offer.named(t, makeCover))
	require.Contains(t, e.lastToast(), "недоступно")
	require.Zero(t, e.sets.Count("SetStickerCover"))
}

func TestCover_afterAFailedDelete(t *testing.T) {
	e := defaultEnv(t)
	e.ownPack()
	offer := e.sendOwn(e.repo.Live(userID)[0])
	e.sets.Fail("DeleteSticker", &stickerbot.RateLimitedError{RetryAfter: 5e9})
	e.press(offer.named(t, deleteIt))
	require.Equal(t, offer.data(t), e.api.lastText(t).data(t), "both buttons come back")

	e.press(offer.named(t, makeCover))

	require.Contains(t, e.api.lastText(t).form["text"], "Поменял обложку")
	e.press(offer.named(t, deleteIt))
	require.Contains(t, e.lastToast(), "недоступно")
	require.Equal(t, 1, e.sets.Count("DeleteSticker"))
}

func TestCover_packRemovedAfterTheOffer(t *testing.T) {
	e := defaultEnv(t)
	e.ownPack()
	p := e.repo.Live(userID)[0]
	offer := e.sendOwn(p)
	require.NoError(t, e.repo.DeletePack(t.Context(), userID, p.ID))

	e.press(offer.named(t, makeCover))

	require.Contains(t, e.api.lastText(t).form["text"], "Не нашёл этот пак")
	require.Empty(t, e.api.lastText(t).data(t))
	require.Zero(t, e.sets.Count("SetStickerCover"))
}

// The offer may be older than the pack's contents.
func TestCover_setChangedAfterTheOffer(t *testing.T) {
	tests := []struct {
		name  string
		setup func(e *env, p stickerbot.Pack)
		want  string
		retry bool
	}{
		{
			name: "sticker deleted by another message",
			setup: func(e *env, p stickerbot.Pack) {
				e.press(e.sendOwn(p).named(e.t, deleteIt))
				require.Contains(e.t, e.api.lastText(e.t).form["text"], "Удалил стикер")
			},
			want: "Этого стикера уже нет в паке",
		},
		{
			name: "sticker deleted in @Stickers",
			setup: func(e *env, p stickerbot.Pack) {
				set := e.sets.Sets[p.Name]
				set.Stickers, set.Emoji = set.Stickers[1:], set.Emoji[1:]
			},
			want: "Этого стикера уже нет в паке",
		},
		{
			name:  "set cannot be read",
			setup: func(e *env, _ stickerbot.Pack) { e.sets.Fail("Get", context.DeadlineExceeded) },
			want:  "Что-то пошло не так", retry: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := defaultEnv(t)
			e.ownPack()
			e.photo("ph2", "🔥")
			p := e.repo.Live(userID)[0]
			offer := e.sendOwn(p)
			tt.setup(e, p)

			e.press(offer.named(t, makeCover))

			failed := e.api.lastText(t)
			require.Contains(t, failed.form["text"], tt.want)
			require.Zero(t, e.sets.Count("SetStickerCover"))
			if !tt.retry {
				require.Empty(t, failed.data(t))
				return
			}
			require.Equal(t, offer.data(t), failed.data(t), "both buttons come back")
			e.sets.Fail("Get", nil)
			e.press(offer.named(t, makeCover))
			require.Contains(t, e.api.lastText(t).form["text"], "Поменял обложку")
		})
	}
}

func TestCover_unsuitableStickers(t *testing.T) {
	e := defaultEnv(t)
	e.ownPack()
	p := e.repo.Live(userID)[0]
	for _, s := range []models.Sticker{
		{FileID: "a", SetName: p.Name, IsAnimated: true}, {FileID: "v", SetName: p.Name, IsVideo: true},
	} {
		e.sticker(s)
		require.Contains(t, e.api.lastText(t).form["text"], "без анимации и видео")
		require.Empty(t, e.api.lastText(t).data(t))
	}
	m := e.ownMosaic(stickerbot.Grid{Cols: 2, Rows: 1})
	require.Empty(t, e.sendOwn(m).named(t, makeCover), "a mosaic takes its own emoji")
	e.sticker(models.Sticker{FileID: "f", SetName: "someone_else"})
	require.Empty(t, e.api.lastText(t).named(t, makeCover))
	// The undo button under a new sticker is not a cover button.
	del := e.api.last(t, "sendSticker").button(t, "st:del:")
	e.press("st:cvs:" + del[len("st:del:"):])
	require.Contains(t, e.lastToast(), "недоступно")
	require.Zero(t, e.sets.Count("SetStickerCover"))
}

func TestCover_stickerFailureRestoresBothButtons(t *testing.T) {
	limited := &stickerbot.RateLimitedError{RetryAfter: 5e9}
	tests := []struct {
		name, method string
		err          error
		want         string
	}{
		{"refused", "SetStickerCover", stickerbot.ErrRejected, "не принял обложку, она осталась прежней"},
		{"rate limited", "SetStickerCover", limited, "подождать 5\u00a0секунд"},
		{"no answer", "SetStickerCover", context.DeadlineExceeded, "не знаю, поменялась ли обложка"},
		{"budget busy", "", admission.ErrBusy, "много картинок в обработке"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			conv := &busyConverter{FakeConverter: fakeConverter(800, 600)}
			e := newEnv(t, conv)
			e.ownPack()
			p := e.repo.Live(userID)[0]
			offer := e.sendOwn(p)
			if tt.method == "" {
				conv.cover = tt.err
			} else {
				e.sets.Fail(tt.method, tt.err)
			}

			e.press(offer.named(t, makeCover))

			failed := e.api.lastText(t)
			require.Contains(t, failed.form["text"], tt.want)
			require.Equal(t, offer.data(t), failed.data(t), "both buttons come back")
			conv.cover = nil
			e.sets.Fail("SetStickerCover", nil)
			e.press(offer.named(t, makeCover))
			require.Contains(t, e.api.lastText(t).form["text"], "Поменял обложку")
		})
	}
}

// busyConverter refuses covers with an error of the media budget.
type busyConverter struct {
	stickerbottest.FakeConverter
	cover error
}

func (c *busyConverter) Cover(ctx context.Context, data []byte) ([]byte, error) {
	if c.cover != nil {
		return nil, c.cover
	}
	return c.FakeConverter.Cover(ctx, data)
}

func TestCover_mosaic(t *testing.T) {
	e := defaultEnv(t)
	m := e.ownMosaic(stickerbot.Grid{Cols: 7, Rows: 6})
	card := e.card(m)

	e.press(card.named(t, "🖼 Обложка"))
	rows := e.api.lastText(t)
	require.Contains(t, rows.form["text"], "мозаики 7×6")
	e.press(rows.named(t, "6"))
	cols := e.api.lastText(t)
	require.Contains(t, cols.form["text"], "Строка 6")
	e.press(cols.named(t, "⬅️ Назад"))
	require.Equal(t, rows.data(t), e.api.lastText(t).data(t))
	e.press(cols.named(t, "7"))

	done := e.api.lastText(t)
	require.Contains(t, done.form["text"], "Поменял обложку пака «Мозаика»")
	require.Equal(t, card.data(t), done.data(t), "the card is back, with the same page")
	last := e.sets.Set(m.Name).Stickers[41].CustomEmojiID
	require.Equal(t, []stickerbottest.EmojiCover{{Name: m.Name, EmojiID: last}}, e.sets.EmojiCovers)

	e.press(rows.named(t, resetCover))
	require.Contains(t, e.api.lastText(t).form["text"], "Сбросил обложку")
	require.Equal(t, stickerbottest.EmojiCover{Name: m.Name}, e.sets.EmojiCovers[1])
	require.Empty(t, e.sets.StickerCovers)

	e.press("st:cvl:" + string(m.ID) + ":s2:7")
	require.Equal(t, rows.data(t), e.api.lastText(t).data(t), "no such row: the first screen")
}

func TestCover_mosaicFails(t *testing.T) {
	tests := []struct {
		name  string
		setup func(e *env, m stickerbot.Pack)
		want  string
		retry bool
		data  []string // the buttons when it cannot be repeated, by prefix
	}{
		{
			name: "edited in @Stickers", setup: func(e *env, m stickerbot.Pack) { e.sets.Fill(m.Name, 1) },
			want: "не совпадает с сеткой", data: []string{resetCover, backToCard},
		},
		{
			name: "set gone", setup: func(e *env, m stickerbot.Pack) { delete(e.sets.Sets, m.Name) },
			want: "Не нашёл этот пак", data: []string{backToPacks},
		},
		{
			name: "refused", setup: func(e *env, _ stickerbot.Pack) { e.sets.Fail("SetEmojiCover", stickerbot.ErrRejected) },
			want: "осталась прежней", retry: true,
		},
		{
			name: "no answer", setup: func(e *env, _ stickerbot.Pack) { e.sets.Lose("SetEmojiCover", context.DeadlineExceeded) },
			want: "не знаю, поменялась ли обложка", retry: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := defaultEnv(t)
			m := e.ownMosaic(stickerbot.Grid{Cols: 3, Rows: 2})
			tt.setup(e, m)
			tile := "st:cvt:" + string(m.ID) + ":s2:4"

			e.press(tile)

			failed := e.api.lastText(t)
			require.Contains(t, failed.form["text"], tt.want)
			if !tt.retry {
				require.Len(t, failed.data(t), len(tt.data))
				for _, name := range tt.data {
					require.NotEmpty(t, failed.named(t, name), name)
				}
				require.Zero(t, e.sets.Count("SetEmojiCover"))
				return
			}
			require.Equal(t, tile, failed.named(t, "Повторить"))
			require.NotEmpty(t, failed.named(t, backToCard))
			require.Equal(t, 1, e.sets.Count("SetEmojiCover"), "never repeated by itself")
		})
	}
}

func TestCover_buttonsOfAnotherKind(t *testing.T) {
	e := defaultEnv(t)
	e.ownPack()
	p := e.repo.Live(userID)[0]
	e.press("st:cvt:" + string(p.ID) + ":s1:1")
	require.Contains(t, e.api.lastText(t).form["text"], "обложка выбирается иначе")
	e.press("st:cvl:" + string(p.ID) + ":s1:1")
	require.Contains(t, e.api.lastText(t).form["text"], "Пришли сюда стикер")
	for _, data := range []string{"st:cvt:" + string(p.ID) + ":s1", "st:cvl:" + string(p.ID) + ":s1:0"} {
		e.press(data)
		require.Contains(t, e.lastToast(), "недоступно", data)
	}
	require.Zero(t, e.sets.Count("SetStickerCover")+e.sets.Count("SetEmojiCover"))
}

func TestCover_resultShownWhenEditFails(t *testing.T) {
	e := defaultEnv(t)
	m := e.ownMosaic(stickerbot.Grid{Cols: 3, Rows: 2})
	e.api.script("editMessageText", messageGone())
	e.press("st:cvt:" + string(m.ID) + ":s2:4")
	shown := e.api.lastText(t)
	require.Equal(t, "sendMessage", shown.method)
	require.Contains(t, shown.form["text"], "Поменял обложку")
	require.Equal(t, 1, e.sets.Count("SetEmojiCover"))
}
