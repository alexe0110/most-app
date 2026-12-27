package docsbot_test

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/docsbottest"
)

func TestService_DiscardAlbum(t *testing.T) {
	dbErr := errors.New("database unavailable")
	tests := []struct {
		name  string
		group string
		offer bool
		err   error
		wantN int
	}{
		{"removes only offered pending originals", "alb", true, nil, 1},
		{"unknown album", "nope", true, nil, 0},
		{"empty group", "", true, nil, 0},
		{"no offered originals", "alb", false, nil, 0},
		{"write failed", "alb", true, dbErr, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := docsbottest.NewFakeRepo()
			repo.DiscardAlbumErr = tt.err
			svc := docsbot.NewService(docsbot.Ports{Repo: repo})
			pending := repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusPending, MediaGroupID: "alb", TgFileUniqueID: "a1"})
			late := repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusPending, MediaGroupID: "alb", TgFileUniqueID: "a2"})
			saved := repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusSaved, MediaGroupID: "alb", TgFileUniqueID: "a3", Category: docsbot.CatOther})
			other := repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusPending, MediaGroupID: "other", TgFileUniqueID: "b1"})
			foreign := repo.Seed(docsbot.Document{UserID: stranger, Status: docsbot.StatusPending, MediaGroupID: "alb", TgFileUniqueID: "c1"})
			single := repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusPending, TgFileUniqueID: "d1"})
			var offered []docsbot.DocumentID
			if tt.offer {
				offered = []docsbot.DocumentID{pending.ID, pending.ID, saved.ID, other.ID, foreign.ID, single.ID}
			}

			n, err := svc.DiscardAlbum(t.Context(), user, tt.group, offered)

			require.ErrorIs(t, err, tt.err)
			require.Equal(t, tt.wantN, n)
			require.Len(t, repo.Docs, 6-tt.wantN)
			for _, kept := range []docsbot.Document{late, saved, other, foreign, single} {
				require.Equal(t, kept, repo.Docs[kept.ID])
			}
			if tt.err == nil {
				n, err = svc.DiscardAlbum(t.Context(), user, tt.group, offered)
				require.NoError(t, err)
				require.Zero(t, n)
			}
		})
	}
}
