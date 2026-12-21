package feedback

import (
	"testing"

	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"
)

// The desk's state is memory only. These tests build a second desk over the
// same store, as the process after a restart, and check that what was lost
// costs nothing but a repeated step.
func TestRestart(t *testing.T) {
	prompt := &models.Message{ID: headerID, Chat: models.Chat{ID: userChat}}
	tests := []struct {
		name   string
		before func(*env)
		after  func(*testing.T, *env)
	}{
		{
			name:   "the prompt is lost: the next message is the bot's",
			before: func(e *env) { e.start() },
			after: func(t *testing.T, e *env) {
				require.False(t, e.message(userText(55, "passport")))
				require.Empty(t, e.api.copies())
			},
		},
		{
			name:   "a stale cancel button still answers",
			before: func(e *env) { e.start() },
			after: func(t *testing.T, e *env) {
				e.desk.Cancel(e.ctx, e.bot, userChat, prompt)
				require.Equal(t, "canceled", e.api.of("editMessageText")[0].text)
			},
		},
		{
			name: "the rest of an album is lost: its late parts are the bot's",
			before: func(e *env) {
				e.start()
				e.message(userPhoto(61, "alb", ""))
			},
			after: func(t *testing.T, e *env) {
				require.False(t, e.message(userPhoto(62, "alb", "")))
				e.timer.fire() // the new process has no flush of the old album
				require.Empty(t, e.api.copies())
			},
		},
		{
			name: "a staff reply still finds its author: the links are in the store",
			before: func(e *env) {
				e.start()
				e.message(userText(55, "hi"))
			},
			after: func(t *testing.T, e *env) {
				e.desk.Reply(e.ctx, e.bot, staffReply(headerID, "fixed"))
				require.Contains(t, e.api.sent(), "-1001: delivered")
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t, supportChat)
			tt.before(e)
			e.timer = &manualTimer{} // the pending album flush died with the process
			e.desk = e.newDesk(supportChat)

			tt.after(t, e)
		})
	}
}
