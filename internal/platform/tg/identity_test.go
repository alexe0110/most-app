package tg

import (
	"io"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMatchUsername(t *testing.T) {
	tests := []struct {
		name       string
		configured string
		actual     string
		want       string
		wantErr    string
	}{
		{name: "equal", configured: "most_files_bot", actual: "most_files_bot", want: "most_files_bot"},
		{name: "@ prefix", configured: "@most_files_bot", actual: "most_files_bot", want: "most_files_bot"},
		{name: "bare @ is empty", configured: "@", actual: "most_files_bot", want: "most_files_bot"},
		{name: "different case", configured: "Most_Files_Bot", actual: "most_files_bot", want: "most_files_bot"},
		{name: "empty configured", configured: "", actual: "most_files_bot", want: "most_files_bot"},
		{name: "mismatch", configured: "most_stickers_bot", actual: "most_files_bot", wantErr: `TELEGRAM_BOT_USERNAME is "most_stickers_bot", but the token belongs to @most_files_bot`},
		{name: "no actual username", configured: "most_files_bot", actual: "", wantErr: "no username"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := matchUsername(tt.configured, tt.actual)

			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				require.Empty(t, got)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tt.want, got)
		})
	}
}

func TestBot_VerifyUsername(t *testing.T) {
	getMe := func(status int, body string) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			_, _ = io.WriteString(w, body)
		}
	}
	tests := []struct {
		name       string
		configured string
		answer     http.HandlerFunc
		want       string
		wantErr    string
	}{
		{"takes the actual username", "@Most_Files_Bot", getMe(http.StatusOK, `{"ok":true,"result":{"id":123,"is_bot":true,"username":"most_files_bot"}}`), "most_files_bot", ""},
		{"rejects another bot", "most_stickers_bot", getMe(http.StatusOK, `{"ok":true,"result":{"id":123,"is_bot":true,"username":"most_files_bot"}}`), "", "TELEGRAM_BOT_USERNAME"},
		{"api error", "", getMe(http.StatusUnauthorized, `{"ok":false,"error_code":401,"description":"Unauthorized"}`), "", "get me"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := downloadBot(t, tt.answer, fileBody(0)) // every API method, getMe too, lands on the first handler

			got, err := b.VerifyUsername(t.Context(), tt.configured)

			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				require.NotContains(t, err.Error(), testToken)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tt.want, got)
		})
	}
}
