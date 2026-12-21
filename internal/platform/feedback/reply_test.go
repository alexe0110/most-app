package feedback

import (
	"errors"
	"testing"

	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"
)

// sentRequest makes user 100 send one request: its header is message headerID
// in the support chat and its copy copyID. The calls so far are forgotten.
func sentRequest(e *env) {
	e.start()
	e.message(userText(55, "hi"))
	e.api.mu.Lock()
	e.api.calls = nil
	e.api.mu.Unlock()
}

func TestDesk_Reply(t *testing.T) {
	toBot := func(u *models.Update) *models.Update {
		u.Message.ReplyToMessage.From = &models.User{ID: testBotID, IsBot: true}
		return u
	}
	private := func(u *models.Update) *models.Update {
		u.Message.Chat = models.Chat{ID: supportChat, Type: models.ChatTypePrivate}
		return u
	}
	tests := []struct {
		name         string
		setup        func(*env)
		update       *models.Update
		wantOrdinary bool
		wantSent     []string
		wantCopies   []string
	}{
		{
			name: "to the header: the user gets a copy, the staff a status", update: staffReply(headerID, "fixed"),
			wantSent: []string{"100: answer", "-1001: delivered"}, wantCopies: []string{"100<--1001:9"},
		},
		{
			name: "to the copy works the same", update: staffReply(copyID, "fixed"),
			wantSent: []string{"100: answer", "-1001: delivered"}, wantCopies: []string{"100<--1001:9"},
		},
		{
			name: "an attachment is copied like a text", update: func() *models.Update {
				u := staffReply(headerID, "")
				u.Message.Photo = []models.PhotoSize{{FileID: "f"}}
				return u
			}(),
			wantSent: []string{"100: answer", "-1001: delivered"}, wantCopies: []string{"100<--1001:9"},
		},
		{
			name: "an anonymous admin is staff too", update: func() *models.Update {
				u := staffReply(headerID, "fixed")
				u.Message.From = &models.User{ID: 1087968824, IsBot: true}
				u.Message.SenderChat = &models.Chat{ID: supportChat, Type: models.ChatTypeSupergroup}
				return u
			}(),
			wantSent: []string{"100: answer", "-1001: delivered"}, wantCopies: []string{"100<--1001:9"},
		},
		{
			name: "a user who blocked the bot", setup: func(e *env) { e.api.blocked["100"] = true }, update: staffReply(headerID, "x"),
			wantSent: []string{"-1001: blocked"},
		},
		{
			name: "another failure", setup: func(e *env) { e.api.copyDown = true }, update: staffReply(headerID, "x"),
			wantSent: []string{"100: answer", "-1001: not delivered"},
		},
		{
			name: "a deleted user is not found, and nothing recreates them", setup: func(e *env) { delete(e.store.tgUsers, testUser) },
			update: toBot(staffReply(headerID, "x")), wantSent: []string{"-1001: not found"},
		},
		{
			name: "unknown in a group, to the bot's own message: not found", update: toBot(staffReply(12345, "x")),
			wantSent: []string{"-1001: not found"},
		},
		{
			name: "unknown in a group, to a member's message: silence", update: func() *models.Update {
				u := staffReply(12345, "among ourselves")
				u.Message.ReplyToMessage.From = &models.User{ID: 556}
				return u
			}(),
		},
		{
			name: "to another bot's message in a shared chat: silence", update: func() *models.Update {
				u := staffReply(12345, "x")
				u.Message.ReplyToMessage.From = &models.User{ID: 456, IsBot: true}
				return u
			}(),
		},
		{
			name: "a failed lookup in a group: silence", setup: func(e *env) { e.store.err = errors.New("db down") },
			update: toBot(staffReply(headerID, "x")),
		},
		{
			name: "unknown in a private support chat: the bot's own message", update: private(staffReply(12345, "passport")),
			wantOrdinary: true,
		},
		{
			name: "a failed lookup in a private support chat: the bot's own message", setup: func(e *env) { e.store.err = errors.New("db down") },
			update: private(staffReply(headerID, "passport")), wantOrdinary: true,
		},
		{
			name: "a reply a bot wrote is no staff answer", update: func() *models.Update {
				u := staffReply(headerID, "x")
				u.Message.From = &models.User{ID: 456, IsBot: true}
				return u
			}(),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t, supportChat)
			sentRequest(e)
			if tt.setup != nil {
				tt.setup(e)
			}
			require.True(t, e.desk.OwnsReply(tt.update))

			ordinary := e.desk.Reply(e.ctx, e.bot, tt.update)

			require.Equal(t, tt.wantOrdinary, ordinary)
			require.Equal(t, tt.wantSent, e.api.sent())
			require.Equal(t, tt.wantCopies, e.api.copies())
			require.Empty(t, e.api.of("forwardMessage"), "staff replies are copied, never forwarded")
		})
	}
}

func TestDesk_Reply_fromABotIsNotLookedUp(t *testing.T) {
	e := newEnv(t, supportChat)
	u := staffReply(headerID, "x")
	u.Message.From = &models.User{ID: 456, IsBot: true}

	e.desk.Reply(e.ctx, e.bot, u)

	require.Zero(t, e.store.authors)
}

func TestDesk_OwnsReply(t *testing.T) {
	inUserChat := userText(9, "passport")
	inUserChat.Message.ReplyToMessage = &models.Message{ID: headerID}
	noReply := staffReply(0, "x")
	noReply.Message.ReplyToMessage = nil
	otherGroup := staffReply(headerID, "x")
	otherGroup.Message.Chat.ID = -2002
	tests := []struct {
		name   string
		chat   int64
		update *models.Update
		want   bool
	}{
		{"a reply in the support chat", supportChat, staffReply(headerID, "x"), true},
		{"a user's reply in their own chat", supportChat, inUserChat, false},
		{"a message that is no reply", supportChat, noReply, false},
		{"a reply in another group", supportChat, otherGroup, false},
		{"feedback off", 0, staffReply(headerID, "x"), false},
		{"a button press", supportChat, &models.Update{CallbackQuery: &models.CallbackQuery{}}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t, tt.chat)

			require.Equal(t, tt.want, e.desk.OwnsReply(tt.update))
		})
	}
}
