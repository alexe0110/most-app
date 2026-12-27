package tg

import (
	"context"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/require"
)

// A photo or a document is sent, or a photo is put in place of another one, and
// Telegram's answer means the same to every call.
func TestSender_media(t *testing.T) {
	t.Parallel()
	calls := []struct {
		method         string
		field, caption string // the form field with the caption, and its value
		do             func(Sender, context.Context) (int, error)
	}{
		{"sendPhoto", "caption", "cap", func(s Sender, ctx context.Context) (int, error) {
			return s.TrySendPhoto(ctx, 42, []byte("png"), "cap")
		}},
		{"sendDocument", "caption", "cap", func(s Sender, ctx context.Context) (int, error) {
			return s.TrySendDocument(ctx, 42, Document{Name: "secret name.pdf", Data: []byte("pdf")}, "cap")
		}},
		{"sendDocument", "parse_mode", "HTML", func(s Sender, ctx context.Context) (int, error) {
			return s.TrySendDocument(ctx, 42, Document{Name: "secret name.pdf", Data: []byte("pdf")}, "<b>cap</b>", WithHTML())
		}},
		{"editMessageMedia", "media", `{"type":"photo","media":"attach://photo.png","caption":"cap"}`, func(s Sender, ctx context.Context) (int, error) {
			return 0, s.TryEditPhoto(ctx, 42, 7, []byte("png"), "cap")
		}},
	}
	const secret = `{"ok":true,"result":{"message_id":9,"caption":"cap","photo":[{"file_id":"secret"}]` // cut short
	tests := []struct {
		name    string
		fail    *apiFailure
		body    string
		refused bool // Telegram certainly did nothing
	}{
		{name: "sent"},
		{name: "refused", fail: &apiFailure{400, "Bad Request: PHOTO_INVALID_DIMENSIONS"}, refused: true},
		{name: "blocked", fail: &apiFailure{403, "Forbidden: bot was blocked by the user"}, refused: true},
		{name: "flood limit", fail: &apiFailure{429, "Too Many Requests: retry after 3"}, refused: true},
		{name: "telegram is down", fail: &apiFailure{502, "Bad Gateway"}},
		{name: "unreadable answer", body: secret},
	}
	for _, tt := range tests {
		for _, call := range calls {
			t.Run(tt.name+"/"+call.method, func(t *testing.T) {
				t.Parallel()
				s, srv, buf := newSendEnv(t, slog.LevelDebug)
				srv.fail = tt.fail
				if tt.body != "" {
					srv.bodies = map[string]string{call.method: tt.body}
				}

				id, err := call.do(s, t.Context())

				require.Equal(t, call.method, srv.last(t).method)
				require.Equal(t, call.caption, srv.last(t).form[call.field])
				require.NotContains(t, buf.String(), "ERROR", "the caller owns the error")
				require.NotContains(t, buf.String(), "secret")
				require.Equal(t, tt.refused, IsRefusal(err))
				require.Equal(t, tt.name == "blocked", IsBlocked(err))
				if tt.fail == nil && tt.body == "" {
					require.NoError(t, err)
					require.Equal(t, call.method != "editMessageMedia", id == 9)
					return
				}
				require.Error(t, err)
				require.Zero(t, id)
				require.NotContains(t, err.Error(), "secret")
			})
		}
	}
}

func TestSender_editPhotoNotModifiedIsSuccess(t *testing.T) {
	t.Parallel()
	s, srv, _ := newSendEnv(t, slog.LevelDebug)
	srv.fail = &apiFailure{400, "Bad Request: message is not modified"}

	require.NoError(t, s.TryEditPhoto(t.Context(), 42, 7, []byte("png"), "same"))
}
