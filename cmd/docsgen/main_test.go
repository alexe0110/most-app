package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRunWritesGeneratedFiles(t *testing.T) {
	out := t.TempDir()
	require.NoError(t, run("../..", out))

	for _, name := range []string{"env.md", "commands.md"} {
		body, err := os.ReadFile(filepath.Join(out, name))
		require.NoError(t, err, name)
		require.Greater(t, len(body), len(header), name)
		require.Equal(t, header, string(body[:len(header)]), name)
	}
}
