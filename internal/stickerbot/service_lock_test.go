package stickerbot_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestLockRespectsContext(t *testing.T) {
	t.Parallel()
	e := defaultEnv()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := e.svc.AddSticker(ctx, alice, pic("a"), smile)
	require.ErrorIs(t, err, context.Canceled)
}
