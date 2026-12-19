package tg

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"
)

func discardLog() *slog.Logger { return slog.New(slog.DiscardHandler) }

// fakeUsers records the last Ensure call.
type fakeUsers struct {
	id      string
	err     error
	calls   int
	gotTgID int64
	gotLang string

	found      bool
	lookupErr  error
	lookups    int
	lookedUpTg int64
}

func (f *fakeUsers) Ensure(_ context.Context, tgUserID int64, lang string) (string, error) {
	f.calls++
	f.gotTgID = tgUserID
	f.gotLang = lang
	return f.id, f.err
}

func (f *fakeUsers) Lookup(_ context.Context, tgUserID int64) (string, bool, error) {
	f.lookups++
	f.lookedUpTg = tgUserID
	return f.id, f.found, f.lookupErr
}

func messageUpdate(tgUserID int64, lang string) *models.Update {
	return &models.Update{
		Message: &models.Message{From: &models.User{ID: tgUserID, LanguageCode: lang}},
	}
}

func TestEnsureUser(t *testing.T) {
	t.Run("stashes id and forwards", func(t *testing.T) {
		users := &fakeUsers{id: "user-1"}
		var gotID string
		var gotOK, nextCalled bool
		h := ensureUser(users, discardLog())(func(ctx context.Context, _ *bot.Bot, _ *models.Update) {
			nextCalled = true
			gotID, gotOK = UserIDFromContext(ctx)
		})

		h(context.Background(), nil, messageUpdate(42, "en"))

		require.True(t, nextCalled)
		require.True(t, gotOK)
		require.Equal(t, "user-1", gotID)
		require.Equal(t, 1, users.calls)
		require.Equal(t, int64(42), users.gotTgID)
		require.Equal(t, "en", users.gotLang)
	})

	t.Run("no sender passes through without upsert", func(t *testing.T) {
		users := &fakeUsers{id: "user-1"}
		var nextCalled bool
		h := ensureUser(users, discardLog())(func(ctx context.Context, _ *bot.Bot, _ *models.Update) {
			nextCalled = true
			_, ok := UserIDFromContext(ctx)
			require.False(t, ok)
		})

		h(context.Background(), nil, &models.Update{})

		require.True(t, nextCalled)
		require.Zero(t, users.calls)
	})

	t.Run("storage error drops the update", func(t *testing.T) {
		users := &fakeUsers{err: errors.New("db down")}
		var nextCalled bool
		h := ensureUser(users, discardLog())(func(context.Context, *bot.Bot, *models.Update) {
			nextCalled = true
		})

		h(context.Background(), nil, messageUpdate(7, "ru"))

		require.False(t, nextCalled, "handler must not run when the user cannot be ensured")
		require.Equal(t, 1, users.calls)
	})
}

func TestEnsureUser_inlineQuery(t *testing.T) {
	update := &models.Update{InlineQuery: &models.InlineQuery{From: &models.User{ID: 42}}}

	t.Run("known user: id stashed, no upsert", func(t *testing.T) {
		users := &fakeUsers{id: "user-1", found: true}
		var gotID string
		var gotOK bool
		h := ensureUser(users, discardLog())(func(ctx context.Context, _ *bot.Bot, _ *models.Update) {
			gotID, gotOK = UserIDFromContext(ctx)
		})

		h(context.Background(), nil, update)

		require.True(t, gotOK)
		require.Equal(t, "user-1", gotID)
		require.Zero(t, users.calls, "inline must not call Ensure")
		require.Equal(t, int64(42), users.lookedUpTg)
	})

	t.Run("unknown user: passes without id", func(t *testing.T) {
		users := &fakeUsers{}
		var nextCalled, gotOK bool
		h := ensureUser(users, discardLog())(func(ctx context.Context, _ *bot.Bot, _ *models.Update) {
			nextCalled = true
			_, gotOK = UserIDFromContext(ctx)
		})

		h(context.Background(), nil, update)

		require.True(t, nextCalled)
		require.False(t, gotOK)
		require.Zero(t, users.calls)
	})

	t.Run("chosen inline result: looked up like a query", func(t *testing.T) {
		users := &fakeUsers{id: "user-1", found: true}
		var gotID string
		h := ensureUser(users, discardLog())(func(ctx context.Context, _ *bot.Bot, _ *models.Update) {
			gotID, _ = UserIDFromContext(ctx)
		})

		h(context.Background(), nil, &models.Update{ChosenInlineResult: &models.ChosenInlineResult{From: models.User{ID: 42}}})

		require.Equal(t, "user-1", gotID)
		require.Zero(t, users.calls, "chosen inline result must not call Ensure")
		require.Equal(t, int64(42), users.lookedUpTg)
	})

	t.Run("chosen inline result of a user never created: passes without id", func(t *testing.T) {
		users := &fakeUsers{}
		var nextCalled, gotOK bool
		h := ensureUser(users, discardLog())(func(ctx context.Context, _ *bot.Bot, _ *models.Update) {
			nextCalled = true
			_, gotOK = UserIDFromContext(ctx)
		})

		h(context.Background(), nil, &models.Update{ChosenInlineResult: &models.ChosenInlineResult{From: models.User{ID: 42}}})

		require.True(t, nextCalled)
		require.False(t, gotOK)
		require.Zero(t, users.calls, "a stranger must not be created by an inline report")
	})

	t.Run("no sender: passes without lookup", func(t *testing.T) {
		users := &fakeUsers{id: "user-1", found: true}
		var nextCalled, gotOK bool
		h := ensureUser(users, discardLog())(func(ctx context.Context, _ *bot.Bot, _ *models.Update) {
			nextCalled = true
			_, gotOK = UserIDFromContext(ctx)
		})

		h(context.Background(), nil, &models.Update{InlineQuery: &models.InlineQuery{}})

		require.True(t, nextCalled)
		require.False(t, gotOK)
		require.Zero(t, users.lookups)
	})

	t.Run("lookup error drops the update", func(t *testing.T) {
		users := &fakeUsers{lookupErr: errors.New("db down")}
		var nextCalled bool
		h := ensureUser(users, discardLog())(func(context.Context, *bot.Bot, *models.Update) { nextCalled = true })

		h(context.Background(), nil, update)

		require.False(t, nextCalled)
	})
}

func chatMessage(typ models.ChatType) *models.Update {
	return &models.Update{Message: &models.Message{
		From: &models.User{ID: 1},
		Chat: models.Chat{ID: -100, Type: typ},
	}}
}

// paymentMessage is a payment service message in a chat of typ: a successful
// payment, or a refund if refunded.
func paymentMessage(typ models.ChatType, refunded bool) *models.Update {
	u := chatMessage(typ)
	if refunded {
		u.Message.RefundedPayment = &models.RefundedPayment{TelegramPaymentChargeID: "ch1"}
	} else {
		u.Message.SuccessfulPayment = &models.SuccessfulPayment{TelegramPaymentChargeID: "ch1"}
	}
	return u
}

func chatCallback(typ models.ChatType) *models.Update {
	return &models.Update{CallbackQuery: &models.CallbackQuery{
		From:    models.User{ID: 1},
		Message: models.MaybeInaccessibleMessage{Message: &models.Message{Chat: models.Chat{ID: -100, Type: typ}}},
	}}
}

func TestPrivateOnly(t *testing.T) {
	tests := []struct {
		name      string
		update    *models.Update
		wantNext  bool
		wantLeave bool
	}{
		{"private message", chatMessage(models.ChatTypePrivate), true, false},
		{"private callback", chatCallback(models.ChatTypePrivate), true, false},
		{"group message", chatMessage(models.ChatTypeGroup), false, true},
		{"supergroup message", chatMessage(models.ChatTypeSupergroup), false, true},
		{"group callback", chatCallback(models.ChatTypeGroup), false, true},
		{"supergroup callback", chatCallback(models.ChatTypeSupergroup), false, true},
		{"channel message", chatMessage(models.ChatTypeChannel), false, false},
		{"channel post", &models.Update{ChannelPost: &models.Message{Chat: models.Chat{ID: -1, Type: models.ChatTypeChannel}}}, false, false},
		{"edited group message", &models.Update{EditedMessage: &models.Message{Chat: models.Chat{ID: -1, Type: models.ChatTypeGroup}}}, false, true},
		{"inaccessible group callback", &models.Update{CallbackQuery: &models.CallbackQuery{
			Message: models.MaybeInaccessibleMessage{
				Type:                models.MaybeInaccessibleMessageTypeInaccessibleMessage,
				InaccessibleMessage: &models.InaccessibleMessage{Chat: models.Chat{ID: -1, Type: models.ChatTypeSupergroup}},
			},
		}}, false, true},
		{"no chat at all", &models.Update{}, false, false},
		{"my_chat_member in group", &models.Update{MyChatMember: &models.ChatMemberUpdated{Chat: models.Chat{ID: -1, Type: models.ChatTypeGroup}}}, false, true},
		{"my_chat_member in supergroup", &models.Update{MyChatMember: &models.ChatMemberUpdated{Chat: models.Chat{ID: -1, Type: models.ChatTypeSupergroup}}}, false, true},
		{"my_chat_member bot left group", &models.Update{MyChatMember: &models.ChatMemberUpdated{Chat: models.Chat{ID: -1, Type: models.ChatTypeGroup}, NewChatMember: models.ChatMember{Type: models.ChatMemberTypeLeft}}}, false, false},
		{"my_chat_member bot kicked from supergroup", &models.Update{MyChatMember: &models.ChatMemberUpdated{Chat: models.Chat{ID: -1, Type: models.ChatTypeSupergroup}, NewChatMember: models.ChatMember{Type: models.ChatMemberTypeBanned}}}, false, false},
		{"my_chat_member bot added to group", &models.Update{MyChatMember: &models.ChatMemberUpdated{Chat: models.Chat{ID: -1, Type: models.ChatTypeGroup}, NewChatMember: models.ChatMember{Type: models.ChatMemberTypeMember}}}, false, true},
		{"my_chat_member in channel", &models.Update{MyChatMember: &models.ChatMemberUpdated{Chat: models.Chat{ID: -1, Type: models.ChatTypeChannel}}}, false, false},
		{"my_chat_member in private (user blocked bot)", &models.Update{MyChatMember: &models.ChatMemberUpdated{Chat: models.Chat{ID: 1, Type: models.ChatTypePrivate}}}, true, false},
		{"edited private message", &models.Update{EditedMessage: &models.Message{Chat: models.Chat{ID: 1, Type: models.ChatTypePrivate}}}, true, false},
		{"edited channel post", &models.Update{EditedChannelPost: &models.Message{Chat: models.Chat{ID: -1, Type: models.ChatTypeChannel}}}, false, false},
		{"callback without message", &models.Update{CallbackQuery: &models.CallbackQuery{From: models.User{ID: 1}}}, false, false},
		{"inline query", &models.Update{InlineQuery: &models.InlineQuery{From: &models.User{ID: 1}}}, true, false},
		{"chosen inline result", &models.Update{ChosenInlineResult: &models.ChosenInlineResult{From: models.User{ID: 1}}}, true, false},
		{"pre-checkout query", &models.Update{PreCheckoutQuery: &models.PreCheckoutQuery{ID: "q", From: &models.User{ID: 1}}}, true, false},
		{"successful payment in a group", paymentMessage(models.ChatTypeGroup, false), true, false},
		{"refunded payment in a supergroup", paymentMessage(models.ChatTypeSupergroup, true), true, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var nextCalled bool
			var left []int64
			leave := func(_ context.Context, _ *bot.Bot, chatID int64) { left = append(left, chatID) }
			h := privateOnly(0, leave, discardLog())(func(context.Context, *bot.Bot, *models.Update) { nextCalled = true })

			h(context.Background(), nil, tt.update)

			require.Equal(t, tt.wantNext, nextCalled)
			if tt.wantLeave {
				require.Len(t, left, 1, "one notice+leave per update")
			} else {
				require.Empty(t, left)
			}
		})
	}
}

func TestPrivateOnly_feedbackGroup(t *testing.T) {
	const feedbackChat = int64(-100)
	reply := func(typ models.ChatType, chatID int64) *models.Update {
		return &models.Update{Message: &models.Message{
			From: &models.User{ID: 1}, Chat: models.Chat{ID: chatID, Type: typ},
			ReplyToMessage: &models.Message{ID: 5},
		}}
	}
	tests := []struct {
		name      string
		update    *models.Update
		wantNext  bool
		wantLeave bool
	}{
		{"reply in feedback group", reply(models.ChatTypeSupergroup, feedbackChat), true, false},
		{"reply in feedback basic group", reply(models.ChatTypeGroup, feedbackChat), true, false},
		{"command reply in feedback group", func() *models.Update {
			u := reply(models.ChatTypeSupergroup, feedbackChat)
			u.Message.Text = "/list"
			return u
		}(), false, false},
		{"plain message in feedback group", chatMessage(models.ChatTypeSupergroup), false, false},
		{"callback in feedback group", chatCallback(models.ChatTypeSupergroup), false, false},
		{"bot added to feedback group", &models.Update{MyChatMember: &models.ChatMemberUpdated{Chat: models.Chat{ID: feedbackChat, Type: models.ChatTypeSupergroup}}}, false, false},
		{"reply in another group", reply(models.ChatTypeSupergroup, -200), false, true},
		{"plain message in another group", &models.Update{Message: &models.Message{Chat: models.Chat{ID: -200, Type: models.ChatTypeGroup}}}, false, true},
		{"payment in feedback group", paymentMessage(models.ChatTypeSupergroup, false), true, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var nextCalled bool
			var left []int64
			leave := func(_ context.Context, _ *bot.Bot, chatID int64) { left = append(left, chatID) }
			h := privateOnly(feedbackChat, leave, discardLog())(func(context.Context, *bot.Bot, *models.Update) { nextCalled = true })

			h(context.Background(), nil, tt.update)

			require.Equal(t, tt.wantNext, nextCalled)
			require.Equal(t, tt.wantLeave, len(left) == 1)
		})
	}
}

func TestPrivateOnly_groupNeverCreatesUser(t *testing.T) {
	users := &fakeUsers{id: "user-1"}
	leave := func(context.Context, *bot.Bot, int64) {}
	var reached bool
	chain := privateOnly(0, leave, discardLog())(ensureUser(users, discardLog())(func(context.Context, *bot.Bot, *models.Update) { reached = true }))

	chain(context.Background(), nil, chatMessage(models.ChatTypeSupergroup))

	require.False(t, reached)
	require.Zero(t, users.calls, "privateOnly must run before ensureUser")
}

func TestPrivateOnly_nonPrivateNeverCreatesUser(t *testing.T) {
	updates := map[string]*models.Update{
		"group callback":      chatCallback(models.ChatTypeGroup),
		"my_chat_member":      {MyChatMember: &models.ChatMemberUpdated{Chat: models.Chat{ID: -1, Type: models.ChatTypeGroup}}},
		"edited group":        {EditedMessage: &models.Message{From: &models.User{ID: 1}, Chat: models.Chat{ID: -1, Type: models.ChatTypeGroup}}},
		"channel post":        {ChannelPost: &models.Message{Chat: models.Chat{ID: -1, Type: models.ChatTypeChannel}}},
		"unknown chat update": {},
	}
	for name, u := range updates {
		t.Run(name, func(t *testing.T) {
			users := &fakeUsers{id: "user-1"}
			var reached bool
			chain := privateOnly(0, func(context.Context, *bot.Bot, int64) {}, discardLog())(
				ensureUser(users, discardLog())(func(context.Context, *bot.Bot, *models.Update) { reached = true }))

			chain(context.Background(), nil, u)

			require.False(t, reached)
			require.Zero(t, users.calls)
		})
	}
}

func TestEnsureUser_feedbackGroupReplyCreatesNoUser(t *testing.T) {
	users := &fakeUsers{id: "user-1"}
	var reached bool
	reply := chatMessage(models.ChatTypeSupergroup)
	reply.Message.Chat.ID = -100
	reply.Message.ReplyToMessage = &models.Message{ID: 5}
	chain := privateOnly(-100, func(context.Context, *bot.Bot, int64) {}, discardLog())(
		ensureUser(users, discardLog())(func(context.Context, *bot.Bot, *models.Update) { reached = true }))

	chain(context.Background(), nil, reply)

	require.True(t, reached, "the reply reaches the handler")
	require.Zero(t, users.calls, "a member of the team gets no account")
}

func TestLeaveGroup_sendsNoticeThenLeaves(t *testing.T) {
	var calls []string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:])
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"ok":true,"result":true}`)
	}))
	t.Cleanup(ts.Close)
	b, err := bot.New("123:ABC", bot.WithServerURL(ts.URL), bot.WithSkipGetMe())
	require.NoError(t, err)

	leaveGroup("only private", discardLog())(context.Background(), b, -100)

	require.Equal(t, []string{"sendMessage", "leaveChat"}, calls)
}

func TestWithTimeout(t *testing.T) {
	exempt := func(u *models.Update) bool { return u.ID == 2 }
	tests := []struct {
		name         string
		updateID     int64
		wantDeadline bool
	}{
		{"regular update gets a deadline", 1, true},
		{"exempt update runs unbounded", 2, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var hasDeadline bool
			h := withTimeout(time.Minute, exempt, discardLog())(func(ctx context.Context, _ *bot.Bot, _ *models.Update) {
				_, hasDeadline = ctx.Deadline()
			})
			h(t.Context(), nil, &models.Update{ID: tt.updateID})
			require.Equal(t, tt.wantDeadline, hasDeadline)
		})
	}
}

func TestWithTimeout_cancelsHungHandler(t *testing.T) {
	var cancelled bool
	h := withTimeout(20*time.Millisecond, nil, discardLog())(func(ctx context.Context, _ *bot.Bot, _ *models.Update) {
		select {
		case <-ctx.Done():
			cancelled = true
		case <-time.After(5 * time.Second):
		}
	})
	h(t.Context(), nil, &models.Update{ID: 1})
	require.True(t, cancelled)
}

func TestEnsureUser_preCheckoutQuery(t *testing.T) {
	users := &fakeUsers{id: "user-1"}
	var reached, gotOK bool
	chain := privateOnly(0, func(context.Context, *bot.Bot, int64) {}, discardLog())(
		ensureUser(users, discardLog())(func(ctx context.Context, _ *bot.Bot, _ *models.Update) {
			reached = true
			_, gotOK = UserIDFromContext(ctx)
		}))

	chain(context.Background(), nil, &models.Update{PreCheckoutQuery: &models.PreCheckoutQuery{
		ID: "q", From: &models.User{ID: 42, LanguageCode: "ru"},
	}})

	require.True(t, reached, "a payment about to be charged reaches the handler")
	require.False(t, gotOK, "confirming a charge needs no account")
	require.Zero(t, users.calls, "a slow store must not delay the answer to Telegram")
	require.Equal(t, "pre_checkout_query", updateKind(&models.Update{PreCheckoutQuery: &models.PreCheckoutQuery{}}))
}

// A payment service message concerns its payer wherever it lands: the sender
// gets an account even in a group, and a failing store still lets it reach
// the handler, without an id.
func TestEnsureUser_paymentService(t *testing.T) {
	tests := []struct {
		name     string
		update   *models.Update
		storeErr error
		wantID   bool
	}{
		{"successful payment from a group", paymentMessage(models.ChatTypeGroup, false), nil, true},
		{"refunded payment from a supergroup", paymentMessage(models.ChatTypeSupergroup, true), nil, true},
		{"successful payment, store fails", paymentMessage(models.ChatTypePrivate, false), errors.New("db down"), false},
		{"refunded payment, store fails", paymentMessage(models.ChatTypeGroup, true), errors.New("db down"), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			users := &fakeUsers{id: "user-1", err: tt.storeErr}
			var left []int64
			var reached, gotOK bool
			chain := privateOnly(0, func(_ context.Context, _ *bot.Bot, chatID int64) { left = append(left, chatID) }, discardLog())(
				ensureUser(users, discardLog())(func(ctx context.Context, _ *bot.Bot, _ *models.Update) {
					reached = true
					_, gotOK = UserIDFromContext(ctx)
				}))

			chain(context.Background(), nil, tt.update)

			require.True(t, reached, "money already moved reaches the handler")
			require.Equal(t, tt.wantID, gotOK)
			require.Equal(t, 1, users.calls)
			require.Equal(t, int64(1), users.gotTgID, "the payer is ensured")
			require.Empty(t, left, "the bot stays in the chat")
		})
	}
}
