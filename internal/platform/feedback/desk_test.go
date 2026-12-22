package feedback

import (
	"errors"
	"testing"
	"time"

	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/tg"
)

func TestDesk_Start(t *testing.T) {
	t.Run("prompts with the cancel button and arms the mode", func(t *testing.T) {
		e := newEnv(t, supportChat)

		e.start()

		require.Equal(t, []string{"100: prompt"}, e.api.sent())
		require.True(t, e.desk.Owns(userText(55, "hi")))
		require.Equal(t, 1, e.desk.pending.Len())
	})
	t.Run("an entry's own prompt replaces the default", func(t *testing.T) {
		e := newEnv(t, supportChat)

		e.desk.Start(e.ctx, e.bot, userChat, userChat, Entry{Source: "payment", Prompt: "about the payment"})

		require.Equal(t, []string{"100: about the payment"}, e.api.sent())
		require.True(t, e.desk.Owns(userText(55, "hi")))
	})
	t.Run("off without a support chat", func(t *testing.T) {
		e := newEnv(t, 0)

		e.start()

		require.False(t, e.desk.Enabled())
		require.Equal(t, []string{"100: unavailable"}, e.api.sent())
		require.False(t, e.message(userText(55, "hi")), "the next message is the bot's again")
		require.Empty(t, e.api.copies())
	})
}

func TestDesk_limit(t *testing.T) {
	now := time.Now()
	tests := []struct {
		name       string
		recent     int  // requests of the user within the hour
		old        int  // requests older than the hour
		others     int  // requests of another user within the hour
		atSend     bool // the requests are made after the prompt, while writing
		storeErr   bool // the count fails
		wantPrompt bool
		wantLast   string
		wantCopied bool
	}{
		{name: "fifth request goes", recent: MaxPerHour - 1, wantPrompt: true, wantLast: "100: sent", wantCopied: true},
		{name: "sixth request is refused at once", recent: MaxPerHour, wantLast: "100: limit"},
		{name: "older than an hour do not count", old: 10, wantPrompt: true, wantLast: "100: sent", wantCopied: true},
		{name: "another user's do not count", others: MaxPerHour, wantPrompt: true, wantLast: "100: sent", wantCopied: true},
		{name: "reached while writing is checked again at send", recent: MaxPerHour, atSend: true, wantPrompt: true, wantLast: "100: limit"},
		{name: "a failed count is left to the send, which fails", storeErr: true, wantPrompt: true, wantLast: "100: failed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t, supportChat)
			seed := func() {
				for range tt.recent {
					e.store.seed(testUser, now.Add(-59*time.Minute))
				}
				for range tt.old {
					e.store.seed(testUser, now.Add(-61*time.Minute))
				}
				for range tt.others {
					e.store.seed("u-2", now.Add(-time.Minute))
				}
			}
			if !tt.atSend {
				seed()
			}
			if tt.storeErr {
				e.store.err = errors.New("db down")
			}

			e.start()
			if tt.atSend {
				seed()
			}
			e.message(userText(55, "one more"))

			sent := e.api.sent()
			require.Equal(t, tt.wantPrompt, sent[0] == "100: prompt", "at the limit the user is not asked to write: %q", sent)
			require.Equal(t, tt.wantLast, sent[len(sent)-1])
			require.Equal(t, tt.wantCopied, len(e.api.copies()) == 1)
		})
	}
}

func TestDesk_Cancel(t *testing.T) {
	prompt := &models.Message{ID: headerID, Chat: models.Chat{ID: userChat}}
	tests := []struct {
		name      string
		msg       *models.Message
		wantEdits int
	}{
		{"the prompt says so and loses its button", prompt, 1},
		{"a prompt Telegram no longer gives is left alone", nil, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t, supportChat)
			e.start()

			e.desk.Cancel(e.ctx, e.bot, userChat, tt.msg)

			edits := e.api.of("editMessageText")
			require.Len(t, edits, tt.wantEdits)
			if tt.wantEdits > 0 {
				require.Equal(t, "canceled", edits[0].text)
			}
			require.False(t, e.message(userText(55, "hi")), "nothing is sent after the cancel")
			require.Empty(t, e.api.copies())
		})
	}
}

func TestDesk_Owns(t *testing.T) {
	command := userText(55, "/help")
	inGroup := userText(55, "hi")
	inGroup.Message.Chat = models.Chat{ID: supportChat, Type: models.ChatTypeSupergroup}
	noSender := userText(55, "hi")
	noSender.Message.From = nil
	payment := userText(55, "")
	payment.Message.SuccessfulPayment = &models.SuccessfulPayment{TelegramPaymentChargeID: "ch1"}
	refund := userText(55, "")
	refund.Message.RefundedPayment = &models.RefundedPayment{TelegramPaymentChargeID: "ch1"}
	tests := []struct {
		name   string
		armed  bool
		update *models.Update
		want   bool
	}{
		{"a message of a user in the mode", true, userText(55, "hi"), true},
		{"a photo of a user in the mode", true, userPhoto(55, "", "look"), true},
		{"refused media is still the mode's, to refuse it", true, userVoice(55, ""), true},
		{"a command leaves it to the bot", true, command, false},
		{"a message outside the private chat", true, inGroup, false},
		{"a message without a sender", true, noSender, false},
		{"a payment of a user in the mode goes to the payment handler", true, payment, false},
		{"a refund of a user in the mode goes to the payment handler", true, refund, false},
		{"a user not in the mode", false, userText(55, "hi"), false},
		{"a button press", true, &models.Update{CallbackQuery: &models.CallbackQuery{From: models.User{ID: userChat}}}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t, supportChat)
			if tt.armed {
				e.start()
			}

			require.Equal(t, tt.want, e.desk.Owns(tt.update))
		})
	}
}

func TestNew_albumDebounce(t *testing.T) {
	tests := []struct {
		name     string
		debounce time.Duration
		want     time.Duration
	}{
		{"zero is the default", 0, DefaultAlbumDebounce},
		{"negative is the default", -time.Second, DefaultAlbumDebounce},
		{"a set wait is kept", time.Second, time.Second},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, New(Config{AlbumDebounce: tt.debounce}).albums.debounce)
		})
	}
}

func TestDesk_Drop(t *testing.T) {
	e := newEnv(t, supportChat)
	require.False(t, e.desk.Active(userChat))
	e.start()
	require.True(t, e.desk.Active(userChat))

	e.desk.Drop(userChat)

	require.False(t, e.desk.Active(userChat))
	require.False(t, e.message(userText(55, "hi")))
	require.Equal(t, []string{"100: prompt"}, e.api.sent(), "dropping says nothing")
}

func TestDesk_memoryIsBounded(t *testing.T) {
	d := New(Config{Chat: supportChat})
	tests := []struct {
		name         string
		ttl, wantTTL time.Duration
		limit        int
	}{
		{"pending prompts", d.pending.TTL(), pendingTTL, d.pending.Limit()},
		{"albums being sent", d.groups.TTL(), groupTTL, d.groups.Limit()},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.wantTTL, tt.ttl)
			require.Equal(t, tg.MaxStoreEntries, tt.limit)
		})
	}
	require.Equal(t, 10*time.Minute, pendingTTL)
	require.Equal(t, time.Minute, groupTTL)
}
