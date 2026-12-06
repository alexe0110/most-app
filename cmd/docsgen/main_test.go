package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRunWritesGeneratedFiles(t *testing.T) {
	out := t.TempDir()
	require.NoError(t, run(context.Background(), "../..", out))

	for _, name := range []string{"schema.md", "env.md", "commands.md", "packages.md"} {
		body, err := os.ReadFile(filepath.Join(out, name))
		require.NoError(t, err, name)
		require.Greater(t, len(body), len(header), name)
		require.Equal(t, header, string(body[:len(header)]), name)
	}
}
