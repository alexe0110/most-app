package oauth

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// The access-token cache lives in memory only. A restarted process starts with
// an empty cache, pays one extra refresh per user and otherwise works the same.
func TestRestart_emptyTokenCacheRefreshesOnce(t *testing.T) {
	store := newFakeStore()
	g := &fakeGoogle{}
	before := newTestService(t, store, nil, g)
	seedIntegration(t, before, store, StatusActive)
	_, err := before.Client(t.Context(), "user-1", "docs")
	require.NoError(t, err)

	after := newServiceAt(t, store, nil, strings.TrimSuffix(before.provider.Endpoint.TokenURL, "/token"))
	for range 2 {
		_, err = after.Client(t.Context(), "user-1", "docs")
		require.NoError(t, err)
	}

	require.Equal(t, int32(2), g.refreshes.Load(), "one refresh before and one after the restart")
}
