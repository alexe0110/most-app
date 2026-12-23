package telegram_test

import (
	"fmt"
	"strconv"
	"testing"
	"time"

	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/stickerbot"
	"github.com/alexe0110/most-app/internal/stickerbot/stickerbottest"
)

const askOne = "Какой эмодзи у стикера? Выбери или пришли свой."

// albumEnv is an env whose converter is scripted by file.
type albumEnv struct {
	*env
	conv *stickerbottest.FileConverter
}

func newAlbumEnv(t *testing.T) albumEnv {
	conv := &stickerbottest.FileConverter{FakeConverter: stickerbottest.FakeConverter{W: 800, H: 600}}
	return albumEnv{newEnv(t, conv), conv}
}

// photoPart is message n of an album: a photo with the file id "f<n>".
func photoPart(n int, caption string) *models.Message {
	return &models.Message{ID: n, Caption: caption, Photo: []models.PhotoSize{{FileID: "small"}, {FileID: fmt.Sprintf("f%d", n), FileSize: 1 << 20}}}
}

func filePart(n int, mimeType string, size int64) *models.Message {
	return &models.Message{ID: n, Document: &models.Document{FileID: fmt.Sprintf("f%d", n), MimeType: mimeType, FileSize: size}}
}

func videoPart(n int) *models.Message {
	return &models.Message{ID: n, Video: &models.Video{FileID: "v"}}
}

// arrive delivers the parts of a media group; their end is timer.fire.
func (e *env) arrive(group string, parts ...*models.Message) {
	for _, p := range parts {
		m := *p
		m.MediaGroupID, m.From, m.Chat = group, &models.User{ID: userTg}, private()
		e.send(&models.Update{Message: &m})
	}
}

// album delivers photos from..to of a group and lets it end.
func (e *env) album(group string, from, to int) {
	for n := from; n <= to; n++ {
		e.arrive(group, photoPart(n, ""))
	}
	e.timer.fire()
}

// tap presses a button and runs the batch it starts, if any.
func (e *env) tap(data string) {
	e.press(data)
	e.timer.fire()
}

// files are the ids of the album's photos from..to.
func files(from, to int) []string {
	var out []string
	for n := from; n <= to; n++ {
		out = append(out, "f"+strconv.Itoa(n))
	}
	return out
}

func TestAlbumIsCollected(t *testing.T) {
	const mb = 1 << 20
	many := func(n int, part func(int) *models.Message) []*models.Message {
		var out []*models.Message
		for i := range n {
			out = append(out, part(i+1))
		}
		return out
	}
	photo := func(n int) *models.Message { return photoPart(n, "") }
	tests := []struct {
		name  string
		parts []*models.Message // in the order of arrival
		texts []string          // all the bot says, before any choice
		files []string          // added after a tap on the first emoji; nil: no question
	}{
		{"two", many(2, photo), []string{"2\u00a0картинки. Какой эмодзи"}, files(1, 2)},
		{"ten", many(10, photo), []string{"10\u00a0картинок. Какой эмодзи"}, files(1, 10)},
		{"out of order", []*models.Message{photo(3), photo(1), photo(2)}, []string{"3\u00a0картинки."}, files(1, 3)},
		{"delivered twice", []*models.Message{photo(1), photo(2), photo(1), photo(2)}, []string{"2\u00a0картинки."}, files(1, 2)},
		{"over the count", many(12, photo), []string{"Не взял: 2 — пришли их отдельно.\n\n10\u00a0картинок."}, files(1, 10)},
		{"over the size", many(7, func(n int) *models.Message { return filePart(n, "image/png", 19*mb) }), []string{"Не взял: 2 — пришли их отдельно.\n\n5\u00a0картинок."}, files(1, 5)},
		{
			"mixed", []*models.Message{videoPart(1), photo(2), filePart(3, "application/pdf", mb), photo(4), {ID: 5, Audio: &models.Audio{FileID: "a"}}},
			[]string{"Не картинки пропустил: 3.\n\n2\u00a0картинки."}, []string{"f2", "f4"},
		},
		{
			"files without a useful type", []*models.Message{filePart(1, "", mb), filePart(2, "application/octet-stream", mb), filePart(3, "?", mb), filePart(4, "image/heic", mb)},
			[]string{"4\u00a0картинки."}, files(1, 4),
		},
		{"a file too large to download", []*models.Message{photo(1), photo(2), filePart(3, "image/png", 21*mb)}, []string{"Файлы больше 20\u00a0МБ не взял: 1"}, files(1, 2)},
		{"no image", []*models.Message{filePart(1, "application/pdf", mb), filePart(2, "text/plain", mb)}, []string{"Пришли картинку"}, nil},
		{"only videos", []*models.Message{videoPart(1), videoPart(2)}, []string{"без анимации и видео"}, nil},
		{"only too large", many(2, func(n int) *models.Message { return filePart(n, "image/png", 21*mb) }), []string{"Файлы больше 20\u00a0МБ не взял: 2"}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newAlbumEnv(t)
			e.arrive("g", tt.parts...)
			require.Empty(t, e.api.all("sendMessage"), "nothing before the album ends")
			e.timer.fire()

			sent := e.api.all("sendMessage")
			require.Len(t, sent, len(tt.texts))
			for i, want := range tt.texts {
				require.Contains(t, sent[i].form["text"], want)
			}
			require.Empty(t, e.conv.Rendered())
			if tt.files == nil {
				require.Empty(t, sent[0].data(t))
				return
			}
			require.NotContains(t, fmt.Sprint(sent[0].data(t)), "st:m:", "no mosaic of an album")
			e.tap(sent[0].button(t, "st:ae:"))
			require.Equal(t, tt.files, e.conv.Rendered())

			e.arrive("g", tt.parts...) // Telegram delivers all of it once more
			calls := len(e.api.all("sendMessage"))
			e.timer.fire()
			require.Len(t, e.api.all("sendMessage"), calls)
			require.Equal(t, tt.files, e.conv.Rendered())
		})
	}
}

// The emoji of an album may come in the caption of any of its messages, the
// first one in the chat counts, and then nothing is asked.
func TestAlbumCaption(t *testing.T) {
	tests := []struct {
		name  string
		parts []*models.Message
		emoji []string // nil: the bot asks
	}{
		{"on the first", []*models.Message{photoPart(1, "🔥"), photoPart(2, "")}, []string{"🔥"}},
		{"on a later one", []*models.Message{photoPart(1, "мои коты"), photoPart(2, "😎🎉")}, []string{"😎", "🎉"}},
		{"on several, out of order", []*models.Message{photoPart(3, "😎"), photoPart(2, "🔥"), photoPart(1, "")}, []string{"🔥"}},
		{"not emoji", []*models.Message{photoPart(1, "мои коты"), photoPart(2, "")}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newAlbumEnv(t)
			e.arrive("g", tt.parts...)
			e.timer.fire()
			if tt.emoji == nil {
				require.Contains(t, e.api.lastText(t).form["text"], "Какой эмодзи")
				require.Empty(t, e.conv.Rendered())
				return
			}
			set := e.sets.Sets[e.repo.Live(userID)[0].Name]
			require.Len(t, set.Emoji, len(tt.parts))
			for _, got := range set.Emoji {
				require.Equal(t, tt.emoji, got)
			}
			require.Contains(t, e.api.lastText(t).form["text"], "✅ Добавил")
			require.Empty(t, e.api.all("sendPhoto"), "no preview")
			require.Empty(t, e.api.all("sendSticker"), "no undo")
		})
	}
}

// An album that turns out to have one image is a lone picture.
func TestAlbumOfOneImage(t *testing.T) {
	tests := []struct {
		name  string
		parts []*models.Message
		texts []string
		added int
	}{
		{"asks for the preview", []*models.Message{photoPart(1, "")}, []string{askOne}, 0},
		{"with emoji", []*models.Message{photoPart(1, "🔥")}, []string{"⏳ Делаю стикер…"}, 1},
		{"next to a video", []*models.Message{videoPart(1), photoPart(2, "")}, []string{"Не картинки пропустил: 1.", askOne}, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newAlbumEnv(t)
			e.arrive("g", tt.parts...)
			e.timer.fire()
			var texts []string
			for _, c := range e.api.all("sendMessage") {
				texts = append(texts, c.form["text"])
			}
			require.Equal(t, tt.texts, texts)
			require.Len(t, e.repo.Live(userID), tt.added)
			if tt.added > 0 {
				require.Len(t, e.api.all("sendSticker"), 1, "with the undo")
				return
			}
			e.press(e.api.lastText(t).button(t, "st:e:"))
			e.confirm()
			require.Equal(t, []int{1}, e.sets.Sizes())
		})
	}
}

func TestAlbumLatePart(t *testing.T) {
	const late = "Часть альбома дошла до меня слишком поздно"
	tests := []struct {
		name  string
		begin func(e albumEnv) // photos 2 and 3 of the album, up to the late part
		joins int              // images to add after the late part; 0: refused
	}{
		{"the bot still asks", func(e albumEnv) { e.album("g", 2, 3) }, 3},
		{"added", func(e albumEnv) { e.album("g", 2, 3); e.tap(e.api.lastText(e.t).button(e.t, "st:ae:")) }, 0},
		{"canceled", func(e albumEnv) { e.album("g", 2, 3); e.tap(e.api.lastText(e.t).button(e.t, "st:ax:")) }, 0},
		{"waiting for a retry", func(e albumEnv) {
			e.conv.On("f3", func() error { return fmt.Errorf("boom") })
			e.album("g", 2, 3)
			e.tap(e.api.lastText(e.t).button(e.t, "st:ae:"))
		}, 0},
		{"its one image still waits", func(e albumEnv) { e.album("g", 2, 2) }, 2},
		{"its one image has a preview", func(e albumEnv) { e.album("g", 2, 2); e.text("🔥") }, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newAlbumEnv(t)
			tt.begin(e)
			rendered := len(e.conv.Rendered())
			sent := len(e.api.all("sendMessage"))

			e.album("g", 1, 1)

			if tt.joins == 0 {
				require.Contains(t, e.api.lastText(t).form["text"], late)
				e.album("g", 4, 5)
				require.Len(t, e.api.all("sendMessage"), sent+1, "told once")
				require.Len(t, e.conv.Rendered(), rendered)
				return
			}
			require.Len(t, e.api.all("sendMessage"), sent, "the question itself is changed")
			ask := e.api.last(t, "editMessageText")
			require.Contains(t, ask.form["text"], fmt.Sprintf("%d\u00a0картинки.", tt.joins))
			e.tap(ask.button(t, "st:ae:"))
			require.Equal(t, files(1, tt.joins), e.conv.Rendered()[rendered:], "in the order of the chat")
		})
	}
}

// A late part during the batch is refused, and the batch goes on.
func TestAlbumLatePartDuringTheBatch(t *testing.T) {
	e := newAlbumEnv(t)
	e.album("g", 1, 3)
	e.conv.On("f2", func() error { e.album("g", 4, 4); return nil })
	e.tap(e.api.lastText(t).button(t, "st:ae:"))
	require.Contains(t, e.api.all("sendMessage")[1].form["text"], "слишком поздно")
	require.Equal(t, files(1, 3), e.conv.Rendered())
	require.Contains(t, e.api.lastText(t).form["text"], "✅ Добавил 3\u00a0стикера в пак")
}

func TestAlbumLateCaptionStartsIt(t *testing.T) {
	e := newAlbumEnv(t)
	e.album("g", 1, 2)
	old := e.api.lastText(t).button(t, "st:ae:")
	e.arrive("g", photoPart(3, "🔥"))
	e.timer.fire()
	require.Equal(t, files(1, 3), e.conv.Rendered())
	e.tap(old)
	require.Contains(t, e.lastToast(), "недоступно")
	require.Len(t, e.conv.Rendered(), 3)
}

// People send twenty photos as two albums at once.
func TestTwoAlbumsBackToBack(t *testing.T) {
	t.Run("captions", func(t *testing.T) {
		e := newAlbumEnv(t)
		e.arrive("a", photoPart(1, "🔥"), photoPart(2, ""))
		e.arrive("b", photoPart(3, "😎"), photoPart(4, ""))
		e.timer.fire()
		require.ElementsMatch(t, files(1, 4), e.conv.Rendered())
		set := e.sets.Sets[e.repo.Live(userID)[0].Name]
		require.ElementsMatch(t, [][]string{{"🔥"}, {"🔥"}, {"😎"}, {"😎"}}, set.Emoji)
		require.Equal(t, []int{4}, e.sets.Sizes(), "one pack")
	})
	t.Run("buttons of both work", func(t *testing.T) {
		e := newAlbumEnv(t)
		e.album("a", 1, 2)
		first := e.api.lastText(t).button(t, "st:ae:")
		e.album("b", 3, 4)
		second := e.api.lastText(t).button(t, "st:ae:")
		e.tap(second)
		e.tap(first)
		require.Equal(t, []string{"f3", "f4", "f1", "f2"}, e.conv.Rendered())
	})
	t.Run("typed emoji goes to the newest, then to the other", func(t *testing.T) {
		e := newAlbumEnv(t)
		e.album("a", 1, 2)
		e.album("b", 3, 4)
		e.text("🔥")
		e.timer.fire()
		require.Equal(t, files(3, 4), e.conv.Rendered())
		require.Len(t, e.api.all("editMessageReplyMarkup"), 1, "the question loses its buttons")
		e.text("😎")
		e.timer.fire()
		require.Equal(t, []string{"f3", "f4", "f1", "f2"}, e.conv.Rendered())
	})
}

// A picture and an album wait side by side: each keeps its buttons, and a typed
// emoji goes to the one that asked last.
func TestAlbumNextToAPicture(t *testing.T) {
	e := newAlbumEnv(t)
	e.album("g", 1, 2)
	album := e.api.lastText(t).button(t, "st:ae:")
	e.photo("alone", "")
	picture := e.api.lastText(t).button(t, "st:e:")

	e.text("не эмодзи")
	require.Contains(t, e.api.lastText(t).form["text"], "Это не эмодзи")
	e.text("🔥")
	require.Equal(t, []string{"alone"}, e.conv.Rendered(), "a preview of the picture")
	e.tap(album)
	require.Equal(t, []string{"alone", "f1", "f2"}, e.conv.Rendered())
	e.press(picture)
	require.Equal(t, []int{2}, e.sets.Sizes())

	e.album("h", 3, 4)
	e.text("😎")
	e.timer.fire()
	require.Equal(t, []int{4}, e.sets.Sizes(), "the album asked last")
}

// A preview that came as a new message is the lowest question: a typed emoji is
// for its picture, though the album was asked about after that picture. So is any
// other screen of the picture that had to become a new message, while the picture
// still waits for its choice.
func TestTypedEmojiAfterAPreviewBelowAnAlbum(t *testing.T) {
	makeLimited := func(e albumEnv, preview call) {
		e.sets.Fail("Create", &stickerbot.RateLimitedError{RetryAfter: time.Minute})
		e.press(preview.named(e.t, makeIt))
		e.sets.Fail("Create", nil)
	}
	tests := []struct {
		name  string
		open  string // the button of the picture's question
		photo answer
		album bool // the emoji is for the album
		// then acts on the preview once another album has asked below it; captions
		// are the answers to the edits of the preview's caption.
		then     func(e albumEnv, ask, preview call)
		captions []answer
	}{
		{name: "a mosaic", open: "st:m:"},
		{name: "a sticker", open: "st:e:"},
		{name: "a text on the old message", open: "st:m:", photo: badPhoto(), album: true},
		{
			name: "another emoji, in the caption", open: "st:e:", album: true,
			then: func(e albumEnv, ask, _ call) { e.press(ask.button(e.t, "st:e:")) },
		},
		{
			name: "another emoji, in a new message", open: "st:e:", captions: []answer{serverError()},
			then: func(e albumEnv, ask, _ call) { e.press(ask.button(e.t, "st:e:")) },
		},
		{
			name: "back from the mosaic", open: "st:m:",
			then: func(e albumEnv, _, preview call) { e.press(preview.named(e.t, backIt)) },
		},
		{
			name: "the mosaic is not made, in the caption", open: "st:m:", album: true,
			then: func(e albumEnv, _, preview call) { makeLimited(e, preview) },
		},
		{
			name: "the mosaic is not made, in a new message", open: "st:m:", captions: []answer{{}, serverError()},
			then: func(e albumEnv, _, preview call) { makeLimited(e, preview) },
		},
		{
			name: "the mosaic is not made, its status in a new message", open: "st:m:", captions: []answer{serverError()},
			then: func(e albumEnv, _, preview call) { makeLimited(e, preview) },
		},
		{
			name: "refused in a new message", open: "st:m:", album: true,
			then: func(e albumEnv, ask, _ call) {
				e.conv.On("alone", func() error { return stickerbot.ErrUnsupportedImage })
				e.press(ask.button(e.t, "st:e:"))
			},
		},
		{
			name: "made, the link in a new message", open: "st:m:", captions: []answer{serverError()}, album: true,
			then: func(e albumEnv, _, preview call) { e.press(preview.named(e.t, makeIt)) },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newAlbumEnv(t)
			e.photo("alone", "")
			ask := e.api.lastText(t)
			e.album("g", 1, 2)
			album := e.api.lastText(t).button(t, "st:ae:")
			lowest := files(1, 2)
			e.api.script("sendPhoto", tt.photo)
			e.press(ask.button(t, tt.open))
			if tt.then != nil {
				preview := e.api.lastText(t)
				e.album("h", 3, 4)
				album, lowest = e.api.lastText(t).button(t, "st:ae:"), files(3, 4)
				e.api.script("editMessageCaption", tt.captions...)
				tt.then(e, ask, preview)
			}
			before := len(e.conv.Rendered())

			e.text("🔥")
			e.timer.fire()

			if tt.album {
				require.Equal(t, lowest, e.conv.Rendered()[before:])
				return
			}
			require.Contains(t, e.api.lastText(t).form["text"], "Эмодзи: 🔥")
			require.Empty(t, e.sets.Sizes(), "the album still waits")
			e.tap(album)
			require.Equal(t, []int{2}, e.sets.Sizes())
		})
	}
}

// An album ends the wait for a title, like a picture, and starts the pack that
// /newpack named.
func TestAlbumAndNewPack(t *testing.T) {
	e := newAlbumEnv(t)
	e.text("/newpack")
	e.album("g", 1, 2)
	e.text("🔥")
	e.timer.fire()
	require.Equal(t, "Мои стикеры @"+botName, e.repo.Live(userID)[0].Title, "the emoji is not a title")

	e.text("/newpack Коты")
	e.album("h", 3, 4)
	e.tap(e.api.lastText(t).button(t, "st:ae:"))
	require.Contains(t, e.api.lastText(t).form["text"], "в пак «Коты»")
	require.Contains(t, e.api.lastText(t).form["text"], "Пак «Коты» новый")
	require.Equal(t, []int{2, 2}, e.sets.Sizes())
}

// In the support mode an album is a request, not stickers.
func TestAlbumInSupportMode(t *testing.T) {
	e := newAlbumEnv(t)
	e.text("/feedback")
	e.arrive("g", photoPart(1, "🔥"), photoPart(2, ""))
	e.timer.fire()
	require.Len(t, e.copies(), 1)
	require.Empty(t, e.conv.Rendered())
}
