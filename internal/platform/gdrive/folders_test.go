package gdrive

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
	"github.com/stretchr/testify/require"
)

// openLocker is a FolderLocker nobody else holds.
type openLocker struct{}

func (openLocker) Acquire(ctx context.Context, _ string) (context.Context, func(), error) {
	return ctx, func() {}, nil
}

func TestUpload_folderCacheIsPerAccount(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		account     string
		wantParent  string
		wantForeign []string
		wantCached  string // testAccount's entry afterwards
	}{
		{
			name: "the account's own folder is reused", account: testAccount,
			wantParent: "alive", wantCached: "alive",
		},
		{
			name: "another account never reads or replaces it", account: "account-b",
			wantParent:  "folder-Паспорт и ID",
			wantForeign: []string{"get:account-b:passport", "save:account-b:passport"},
			wantCached:  "alive",
		},
		{
			name: "an unknown account skips the cache", account: "",
			wantParent: "folder-Паспорт и ID", wantCached: "alive",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := &fakeDrive{}
			cache := newFakeCache()
			cache.ids["passport"] = "alive"
			svc := newService(t, d, fakeClients{}, cache)
			up := testUpload()
			up.Account = tt.account

			_, err := svc.Upload(context.Background(), "user-1", up)

			require.NoError(t, err)
			require.Equal(t, tt.wantParent, d.uploadParent)
			require.Equal(t, tt.wantForeign, cache.foreign)
			require.Equal(t, tt.wantCached, cache.ids["passport"])
			require.Empty(t, cache.deleted)
		})
	}
}

func TestUpload_cachedFolderMustBelongToAccountAndRoot(t *testing.T) {
	tests := []struct {
		name  string
		drive *fakeDrive
	}{
		{"another owner", &fakeDrive{foreignFolders: map[string]bool{"cached": true}}},
		{"another parent", &fakeDrive{folderParents: map[string][]string{"cached": {"other-root"}}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cache := newFakeCache()
			cache.ids["passport"] = "cached"
			svc := newService(t, tt.drive, fakeClients{}, cache)
			_, err := svc.Upload(t.Context(), "user-1", testUpload())
			require.NoError(t, err)
			require.Equal(t, []string{"passport"}, cache.deleted)
			require.Equal(t, "folder-Паспорт и ID", tt.drive.uploadParent)
		})
	}
}

// A folder whose creation got no clear answer is looked for before another one
// is made; a refused creation is repeated at once.
func TestUpload_folderCreationOutcome(t *testing.T) {
	t.Parallel()
	storageFull := fault{name: "403 storage full", status: http.StatusForbidden, body: storageQuotaReason}
	tests := []struct {
		fault   fault
		landed  bool
		wantErr error
	}{
		{fault: faultRateLimited},
		{fault: fault{name: "400", status: http.StatusBadRequest}},
		{fault: storageFull, wantErr: ErrStorageFull},
		{fault: faultGrantGone, wantErr: ErrAccessRevoked},
		{fault: faultUnavailable},
		{fault: faultUnavailable, landed: true},
		{fault: faultTimeout},
		{fault: faultTimeout, landed: true},
		{fault: faultBroken},
		{fault: faultBroken, landed: true},
		{fault: faultNoID, landed: true},
		{fault: faultCutBody, landed: true},
	}
	for _, tt := range tests {
		name := tt.fault.name
		if tt.landed {
			name += ", folder made"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			d := &fakeDrive{}
			cache := newFakeCache()
			tr := &faultyTransport{match: isFolderCreate, fault: tt.fault, landed: tt.landed, times: 1}
			svc := newFaultyService(t, d, cache, tr)

			_, err := svc.Upload(t.Context(), "user-1", testUpload())
			require.Error(t, err)
			require.NotErrorIs(t, err, ErrNotOwner, "a repeat may help")
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
			}
			require.Equal(t, tt.fault.refused(), len(cache.pending) == 0, "only a refusal frees the folder at once")

			_, err = svc.Upload(t.Context(), "user-1", testUpload())
			if tt.fault.refused() || tt.landed {
				require.NoError(t, err)
			} else {
				require.Error(t, err)
				require.NotErrorIs(t, err, ErrNotOwner)
				require.Equal(t, 1, tr.seen, "not created while the first answer is unknown")
				cache.age(folderReservationTTL)
				_, err = svc.Upload(t.Context(), "user-1", testUpload())
				require.NoError(t, err)
			}

			require.Equal(t, []string{DefaultRootFolder, "Паспорт и ID"}, d.created, "each folder is made once")
			require.Empty(t, cache.pending)
			require.Equal(t, 1, d.uploads)
		})
	}
}

// The reservation must run out before the job does, or its last attempt would
// still wait for a folder nobody is making.
func TestFolderReservation_endsBeforeLastAttempt(t *testing.T) {
	t.Parallel()
	const maxAttempts = 5 // platform/jobs' MaxAttempts
	var policy river.DefaultClientRetryPolicy
	for range 1000 { // the backoff has a random part of 10 %
		// The fourth attempt is the last one whose reservation the fifth meets.
		job := &rivertype.JobRow{Attempt: maxAttempts - 1, Errors: make([]rivertype.AttemptError, maxAttempts-2)}
		before := time.Now()
		require.Greater(t, policy.NextRetry(job).Sub(before), folderReservationTTL)
	}
}
