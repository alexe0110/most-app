package telegram_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/stickerbot"
)

// A typed emoji goes to whatever asked last; once that is taken, to the one
// still waiting.
func TestTypedEmojiAfterAPictureAndAnAlbum(t *testing.T) {
	e := newAlbumEnv(t)
	e.photo("alone", "")
	e.album("g", 1, 2)

	e.text("🔥")
	e.timer.fire()
	require.Equal(t, files(1, 2), e.conv.Rendered(), "the album asked last")

	e.text("😎")
	require.Equal(t, []string{"f1", "f2", "alone"}, e.conv.Rendered(), "a preview of the picture")
}

// The question about another emoji is an edit of the status, so it takes the
// typed one only if nothing below it asks.
func TestTypedEmojiAfterARefusedOne(t *testing.T) {
	during := func(e albumEnv, act func()) { // Telegram refuses the emoji of the first image
		e.sets.Fail("Create", stickerbot.ErrBadEmoji)
		e.conv.On("f1", func() error { act(); return nil })
	}
	none := func() {}
	tests := []struct {
		name string
		act  func(e albumEnv) // up to the refusal
		want string           // what the typed emoji is for
	}{
		{"nothing else asks", func(e albumEnv) {
			during(e, none)
			e.tap(e.ready(2))
		}, "f1"},
		{"a picture during the batch", func(e albumEnv) {
			during(e, func() { e.photo("alone", "") })
			e.tap(e.ready(2))
		}, "alone"},
		{"a picture during a batch with a caption", func(e albumEnv) {
			during(e, func() { e.photo("alone", "") })
			e.arrive("g", photoPart(1, "🔥"), photoPart(2, ""))
			e.timer.fire()
		}, "alone"},
		{"a picture before the tap", func(e albumEnv) {
			during(e, none)
			tap := e.ready(2)
			e.photo("alone", "")
			e.tap(tap)
		}, "alone"},
		{"a picture before the album", func(e albumEnv) {
			during(e, none)
			e.photo("alone", "")
			e.arrive("g", photoPart(1, "🔥"), photoPart(2, ""))
			e.timer.fire()
		}, "f1"},
		{"a picture before the retry, which goes below", func(e albumEnv) {
			e.conv.On("f1", func() error { return errors.New("boom") })
			e.tap(e.ready(2))
			retry := e.api.lastText(e.t).button(e.t, "st:ar:")
			e.photo("alone", "")
			e.sets.Fail("Add", stickerbot.ErrBadEmoji)
			e.conv.On("f1", nil)
			e.tap(retry)
			e.sets.Fail("Add", nil)
		}, "f1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newAlbumEnv(t)
			tt.act(e)
			require.Contains(t, fmt.Sprint(e.api.all("editMessageText")), "Telegram не принял этот эмодзи.")
			e.sets.Fail("Create", nil)
			e.conv.On("f1", nil)
			before := len(e.conv.Rendered())

			e.text("😎")
			e.timer.fire()

			require.Equal(t, tt.want, e.conv.Rendered()[before])
		})
	}
}

// A late image turns the question about a picture into the album's; it stays
// above the question asked since.
func TestTypedEmojiAfterAPictureBecameAnAlbum(t *testing.T) {
	e := newAlbumEnv(t)
	e.album("g", 1, 1)
	e.album("h", 3, 4)
	e.album("g", 2, 2)
	require.Contains(t, e.api.lastText(t).form["text"], "2\u00a0картинки.")

	e.text("🔥")
	e.timer.fire()
	require.Equal(t, files(3, 4), e.conv.Rendered(), "the lowest question")

	e.text("🔥")
	e.timer.fire()
	require.Equal(t, append(files(3, 4), files(1, 2)...), e.conv.Rendered())
}

// A forwarded sticker takes no emoji, so it does not steal them from an album.
func TestTypedEmojiAfterAnAlbumAndASticker(t *testing.T) {
	e := newAlbumEnv(t)
	e.album("g", 1, 2)
	e.sticker(models.Sticker{FileID: "x", FileUniqueID: "u"})

	e.text("🔥")
	e.timer.fire()

	require.Equal(t, files(1, 2), e.conv.Rendered())
}

// The wait for a title is newer than the album's question: it takes the text
// first, and the album waits on.
func TestTitleWaitOverAnAlbum(t *testing.T) {
	e := newAlbumEnv(t)
	e.album("g", 1, 2)
	e.text("/newpack")

	e.text("🔥")
	e.timer.fire()
	require.Empty(t, e.conv.Rendered(), "an emoji is not a title")

	e.text("Коты")
	e.text("🔥")
	e.timer.fire()
	require.Equal(t, files(1, 2), e.conv.Rendered())
	require.Equal(t, "Коты @"+botName, e.repo.Live(userID)[0].Title)
}

// A joined image gives the question new buttons: a tap already on its way from
// the old ones adds nothing and says so.
func TestAlbumTapOnAReplacedQuestion(t *testing.T) {
	e := newAlbumEnv(t)
	e.album("g", 2, 3)
	emoji := e.api.lastText(t).button(t, "st:ae:")
	cancel := e.api.lastText(t).button(t, "st:ax:")
	e.album("g", 1, 1)

	for _, data := range []string{emoji, cancel} {
		e.tap(data)
		require.Contains(t, e.lastToast(), "недоступно")
	}
	require.Empty(t, e.conv.Rendered())
	e.tap(e.api.last(t, "editMessageText").button(t, "st:ae:"))
	require.Equal(t, files(1, 3), e.conv.Rendered())
}

// Telegram delivers the only image of an album once more.
func TestAlbumOfOneImageDeliveredTwice(t *testing.T) {
	e := newAlbumEnv(t)
	e.album("g", 1, 1)
	e.album("g", 1, 1)

	require.Len(t, e.api.all("sendMessage"), 1, "one question, nothing about late parts")
}

// The group id alone does not name an album.
func TestAlbumsOfTwoChatsWithOneGroupID(t *testing.T) {
	e := newAlbumEnv(t)
	e.arrive("g", photoPart(1, ""), photoPart(2, ""))
	for n := 3; n <= 4; n++ {
		m := *photoPart(n, "")
		m.MediaGroupID, m.From, m.Chat = "g", &models.User{ID: userTg}, models.Chat{ID: 200, Type: models.ChatTypePrivate}
		e.send(&models.Update{Message: &m})
	}
	e.timer.fire()

	var chats []string
	for _, c := range e.api.all("sendMessage") {
		require.Contains(t, c.form["text"], "2\u00a0картинки.")
		chats = append(chats, c.form["chat_id"])
	}
	require.ElementsMatch(t, []string{"100", "200"}, chats)
}

// Deleting the data forgets what was sent before it, not what comes after.
func TestAlbumRightAfterDeleteMyData(t *testing.T) {
	e := newAlbumEnv(t)
	e.album("g", 1, 2)
	e.press("st:wy")

	e.album("g", 1, 2)
	require.Contains(t, e.api.lastText(t).form["text"], "2\u00a0картинки.")
	e.tap(e.api.lastText(t).button(t, "st:ae:"))

	require.Equal(t, files(1, 2), e.conv.Rendered())
	require.Equal(t, []int{2}, e.sets.Sizes())
}
