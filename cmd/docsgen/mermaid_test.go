package main

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMermaidID(t *testing.T) {
	tests := []struct{ in, want string }{
		{in: "docsbot/telegram", want: "docsbot_telegram"},
		{in: "cmd/docs-bot", want: "cmd_docs_bot"},
		{in: "ok_1", want: "ok_1"},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			require.Equal(t, tt.want, mermaidID(tt.in))
		})
	}
}

func TestMermaidLabelQuotes(t *testing.T) {
	require.Equal(t, `"a/b"`, mermaidLabel("a/b"))
	require.Equal(t, `"say #quot;hi#quot;"`, mermaidLabel(`say "hi"`))
}
