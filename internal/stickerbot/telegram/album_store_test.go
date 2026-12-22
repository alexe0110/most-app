package telegram_test

import (
	"testing"

	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"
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
		require.Contains(t, c.form["text"], "2 картинки.")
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
	require.Contains(t, e.api.lastText(t).form["text"], "2 картинки.")
	e.tap(e.api.lastText(t).button(t, "st:ae:"))

	require.Equal(t, files(1, 2), e.conv.Rendered())
	require.Equal(t, []int{2}, e.sets.Sizes())
}
