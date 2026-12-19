package oauth

import (
	"context"
	"net/http"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
)

type stalledClaimStore struct {
	Store
}

func (s stalledClaimStore) ClaimState(ctx context.Context, _ Claim) (State, error) {
	<-ctx.Done()
	return State{}, ctx.Err()
}

func TestCallbackBoundsClaim(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		svc := newServiceAt(t, newFakeStore(), nil, "https://example.invalid")
		svc.store = stalledClaimStore{Store: svc.store}
		start := time.Now()
		rec := doCallback(t, svc, "?state=state&code=code")
		require.Equal(t, callbackTimeout, time.Since(start))
		require.Equal(t, http.StatusFound, rec.Code)
		require.Equal(t, svc.botURL, rec.Header().Get("Location"))
	})
}
