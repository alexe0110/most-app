package handoff_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/handoff"
)

func TestLink(t *testing.T) {
	tests := []struct{ payload, want string }{
		{handoff.FilesPhoto, "https://t.me/other_bot?start=files_photo"},
		{handoff.FilesPDF, "https://t.me/other_bot?start=files_pdf"},
		{handoff.FilesMeta, "https://t.me/other_bot?start=files_meta"},
		{handoff.ToolsSave, "https://t.me/other_bot?start=tools_save"},
	}
	for _, tt := range tests {
		t.Run(tt.payload, func(t *testing.T) {
			require.Regexp(t, `^[A-Za-z0-9_-]{1,64}$`, tt.payload, "what Telegram takes in a link")
			require.Equal(t, tt.want, handoff.Link("other_bot", tt.payload))
		})
	}
}
