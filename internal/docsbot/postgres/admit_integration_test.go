//go:build integration

package postgres_test

import (
	"context"
	"fmt"
	"math"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/platform/db/dbtest"
)

func TestAdmit_outcomes(t *testing.T) {
	wide := math.MaxInt32
	full := docsbot.IntakeLimits{RecentSince: time.Now().Add(-time.Hour), MaxTotal: 1, MaxRecent: wide, MaxPending: wide}
	rate := func(since time.Duration) docsbot.IntakeLimits {
		return docsbot.IntakeLimits{RecentSince: time.Now().Add(-since), MaxTotal: wide, MaxRecent: 1, MaxPending: wide}
	}
	tests := []struct {
		name    string
		unique  string // "known" is the seeded file, aged five minutes
		limits  docsbot.IntakeLimits
		owner   string // "active", "deleted" or "missing"
		want    docsbot.AdmissionOutcome
		wantErr error
	}{
		{"new file at the quota", "new", full, "active", docsbot.AdmissionQuota, nil},
		{"known file at the quota is a duplicate", "known", full, "active", docsbot.AdmissionDuplicate, nil},
		{"row inside the window counts", "new", rate(time.Hour), "active", docsbot.AdmissionRateLimited, nil},
		{"row before the window does not", "new", rate(time.Minute), "active", docsbot.AdmissionCreated, nil},
		{"soft-deleted owner", "new", openLimits(), "deleted", "", docsbot.ErrNotFound},
		{"missing owner", "new", openLimits(), "missing", "", docsbot.ErrNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pool := dbtest.New(t)
			repo := newAdapters(pool, noJobs{})
			user := docsbot.UserID(makeUser(t, repo, 910).ID.String())
			ctx := t.Context()
			known := albumDoc(t, repo, user, "", "known")
			_, err := pool.Exec(ctx, `update documents set created_at = now() - interval '5 minutes' where id = $1::uuid`, string(known.ID))
			require.NoError(t, err)
			switch tt.owner {
			case "deleted":
				require.NoError(t, repo.DeleteUserData(ctx, user))
			case "missing":
				user = docsbot.UserID("00000000-0000-0000-0000-000000000000")
			}

			adm, err := repo.Admit(ctx, sent(user, tt.unique), tt.limits)

			require.ErrorIs(t, err, tt.wantErr)
			require.Equal(t, tt.want, adm.Outcome)
			if tt.want == docsbot.AdmissionDuplicate {
				require.Equal(t, known.ID, adm.Doc.ID)
			}
			var rows int
			require.NoError(t, pool.QueryRow(ctx, `select count(*) from documents where tg_file_unique_id = 'new'`).Scan(&rows))
			require.Equal(t, btoi(tt.want == docsbot.AdmissionCreated), rows, "only an admitted file is stored")
		})
	}
}

// Senders of one user race for the last free slot: the owner lock lets exactly
// one in. A second user racing at the same time gets its own slot.
func TestAdmit_racesForTheLastSlot(t *testing.T) {
	const senders = 8
	wide := math.MaxInt32
	tests := []struct {
		name     string
		limits   docsbot.IntakeLimits
		sameFile bool
		loser    docsbot.AdmissionOutcome
	}{
		{"last pending slot", docsbot.IntakeLimits{MaxTotal: wide, MaxRecent: wide, MaxPending: 3}, false, docsbot.AdmissionTooManyPending},
		{"last recent slot", docsbot.IntakeLimits{MaxTotal: wide, MaxRecent: 3, MaxPending: wide}, false, docsbot.AdmissionRateLimited},
		{"last total slot", docsbot.IntakeLimits{MaxTotal: 3, MaxRecent: wide, MaxPending: wide}, false, docsbot.AdmissionQuota},
		{"one file sent many times", openLimits(), true, docsbot.AdmissionDuplicate},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pool := dbtest.New(t)
			repo := newAdapters(pool, noJobs{})
			users := []docsbot.UserID{docsbot.UserID(makeUser(t, repo, 920).ID.String()), docsbot.UserID(makeUser(t, repo, 921).ID.String())}
			ctx := t.Context()
			tt.limits.RecentSince = time.Now().Add(-time.Hour)
			for _, u := range users {
				albumDoc(t, repo, u, "", "seed-1")
				albumDoc(t, repo, u, "", "seed-2")
			}

			got := make([]docsbot.Admission, 2*senders)
			errs := make([]error, 2*senders)
			var wg sync.WaitGroup
			start := make(chan struct{})
			for i := range got {
				unique := fmt.Sprintf("race-%d", i)
				if tt.sameFile {
					unique = "race"
				}
				wg.Add(1)
				go func() {
					defer wg.Done()
					<-start
					got[i], errs[i] = repo.Admit(ctx, sent(users[i%2], unique), tt.limits)
				}()
			}
			close(start)
			wg.Wait()

			for ui, u := range users {
				var created docsbot.DocumentID
				outcomes := map[docsbot.AdmissionOutcome]int{}
				for i := ui; i < len(got); i += 2 {
					require.NoError(t, errs[i])
					outcomes[got[i].Outcome]++
					if got[i].Outcome == docsbot.AdmissionCreated {
						created = got[i].Doc.ID
					}
				}
				require.Equal(t, map[docsbot.AdmissionOutcome]int{docsbot.AdmissionCreated: 1, tt.loser: senders - 1}, outcomes)
				for i := ui; tt.sameFile && i < len(got); i += 2 {
					require.Equal(t, created, got[i].Doc.ID, "every sender is answered by the one document")
				}
				var rows int
				require.NoError(t, pool.QueryRow(ctx, `select count(*) from documents where user_id = $1::uuid`, string(u)).Scan(&rows))
				require.Equal(t, 3, rows)
			}
		})
	}
}

// Admit waits for an open transaction holding its user's owner lock, or giving
// an existing document the same file without that lock (a content replace),
// and then answers by what committed. Another user's admission does not wait.
func TestAdmit_waitsForConflictingWriters(t *testing.T) {
	tests := []struct {
		name   string
		hold   string // run in the open transaction: $1 is the user, $2 an existing document
		commit bool
		want   docsbot.AdmissionOutcome
	}{
		{"owner lock", `select from users where id = $1::uuid and $2::uuid is not null for no key update`, false, docsbot.AdmissionCreated},
		{"same file given to another document", `update documents set tg_file_unique_id = 'new' where user_id = $1::uuid and id = $2::uuid`, true, docsbot.AdmissionDuplicate},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pool := dbtest.New(t)
			repo := newAdapters(pool, noJobs{})
			a := docsbot.UserID(makeUser(t, repo, 930).ID.String())
			b := docsbot.UserID(makeUser(t, repo, 931).ID.String())
			ctx := t.Context()
			existing := albumDoc(t, repo, a, "", "old")
			tx, err := pool.Begin(ctx)
			require.NoError(t, err)
			defer func() { _ = tx.Rollback(t.Context()) }() // no-op once the transaction ended
			_, err = tx.Exec(ctx, tt.hold, string(a), string(existing.ID))
			require.NoError(t, err)

			quick, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			other, err := repo.Admit(quick, sent(b, "new"), openLimits())
			require.NoError(t, err, "another user does not wait")
			require.Equal(t, docsbot.AdmissionCreated, other.Outcome)

			type result struct {
				adm docsbot.Admission
				err error
			}
			done := make(chan result, 1)
			go func() {
				adm, err := repo.Admit(ctx, sent(a, "new"), openLimits())
				done <- result{adm, err}
			}()
			waitBlockedBy(t, pool, tx.Conn().PgConn().PID())
			if tt.commit {
				require.NoError(t, tx.Commit(ctx))
			} else {
				require.NoError(t, tx.Rollback(ctx))
			}

			got := <-done
			require.NoError(t, got.err)
			require.Equal(t, tt.want, got.adm.Outcome)
			if tt.want == docsbot.AdmissionDuplicate {
				require.Equal(t, existing.ID, got.adm.Doc.ID)
			}
		})
	}
}
