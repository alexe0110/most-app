package tg

import (
	"log/slog"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSender_photo(t *testing.T) {
	t.Parallel()
	const secret = `{"ok":true,"result":{"message_id":9,"caption":"cap","photo":[{"file_id":"secret"}]` // cut short
	tests := []struct {
		name    string
		fail    *apiFailure
		body    string
		refused bool // Telegram certainly did not send it
	}{
		{name: "sent"},
		{name: "refused", fail: &apiFailure{400, "Bad Request: PHOTO_INVALID_DIMENSIONS"}, refused: true},
		{name: "blocked", fail: &apiFailure{403, "Forbidden: bot was blocked by the user"}, refused: true},
		{name: "flood limit", fail: &apiFailure{429, "Too Many Requests: retry after 3"}, refused: true},
		{name: "telegram is down", fail: &apiFailure{502, "Bad Gateway"}},
		{name: "unreadable answer", body: secret},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			s, srv, buf := newSendEnv(t, slog.LevelDebug)
			srv.fail = tt.fail
			if tt.body != "" {
				srv.bodies = map[string]string{"sendPhoto": tt.body}
			}

			id, err := s.TrySendPhoto(t.Context(), 42, []byte("png"), "cap")

			require.Equal(t, "cap", srv.last(t).form["caption"])
			require.NotContains(t, buf.String(), "ERROR", "the caller owns the error")
			require.Equal(t, tt.refused, IsRefusal(err))
			require.Equal(t, tt.name == "blocked", IsBlocked(err))
			if tt.fail == nil && tt.body == "" {
				require.NoError(t, err)
				require.Equal(t, 9, id)
				return
			}
			require.Error(t, err)
			require.Zero(t, id)
			require.NotContains(t, err.Error(), "secret")
		})
	}
}
