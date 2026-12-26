package converter

import (
	"context"
	"strings"

	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/platform/tg"
)

// CallbackPrefix tags every inline button this feature owns or once owned. The docs
// adapter answers the ones that no longer do anything.
const CallbackPrefix = "conv:"

// Actions of the buttons, "conv:<action>:<token>".
const (
	actAlbum = "alb"  // merges an album into a PDF
	actSave  = "sv"   // saves the result
	actSkip  = "skip" // keeps only the file
)

// callbackData is the parsed data of an inline button. Telegram limits the data to
// 64 bytes, so it holds a short token only.
type callbackData struct {
	action string
	token  string // "" when the data has none
}

// parseCallback splits button data; false when the prefix is not the converter's.
// The parts are not validated: a handler refuses what it cannot use.
func parseCallback(data string) (callbackData, bool) {
	rest, ok := strings.CutPrefix(data, CallbackPrefix)
	if !ok {
		return callbackData{}, false
	}
	action, token, _ := strings.Cut(rest, ":")
	return callbackData{action: action, token: token}, true
}

// buttonData is the data of a button, the inverse of parseCallback.
func buttonData(action, token string) string { return CallbackPrefix + action + ":" + token }

// AlbumCB is the data of the "one PDF" button of an album; token comes from
// RegisterAlbum.
func AlbumCB(token string) string { return buttonData(actAlbum, token) }

// ownsCallback matches the buttons that work.
func ownsCallback(update *models.Update) bool {
	if update.CallbackQuery == nil {
		return false
	}
	data, _ := parseCallback(update.CallbackQuery.Data) // the zero data matches no action
	switch data.action {
	case actAlbum, actSave, actSkip:
		return true
	}
	return false
}

// press is one inline-button press, read once from the update so that handlers
// neither re-parse the data nor reach into the Telegram models.
type press struct {
	queryID string
	tgUser  int64          // Telegram user id: the key of every per-user memory
	user    docsbot.UserID // internal id the auth middleware put in ctx
	hasUser bool
	chatID  int64
	msgID   int
	// hasMsg is false when Telegram no longer gives the message (too old); then
	// chatID and msgID are zero and msg is nil.
	hasMsg bool
	msg    *models.Message
	data   callbackData
}

func newPress(ctx context.Context, q *models.CallbackQuery) press {
	// The docs adapter reads the id the same way; the converter cannot import it.
	user, hasUser := tg.UserIDFromContext(ctx)
	data, _ := parseCallback(q.Data) // the zero data matches no action
	p := press{queryID: q.ID, tgUser: q.From.ID, user: docsbot.UserID(user), hasUser: hasUser, data: data}
	if m := q.Message.Message; m != nil {
		p.chatID, p.msgID, p.hasMsg, p.msg = m.Chat.ID, m.ID, true, m
	}
	return p
}
