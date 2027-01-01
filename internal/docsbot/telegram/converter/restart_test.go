package converter_test

import (
	"maps"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/docsbottest"
	"github.com/alexe0110/most-app/internal/docsbot/telegram/converter"
	"github.com/alexe0110/most-app/internal/platform/tg"
)

// pendingAlbum is two photos of an album in the database of a bot that has just
// started and remembers nothing of them.
func pendingAlbum(t *testing.T) (*convHarness, []docsbot.DocumentID) {
	t.Helper()
	h := newConvHarness(t)
	var photos []docsbot.DocumentID
	for _, uid := range []string{"p1", "p2"} {
		photos = append(photos, h.repo.Seed(docsbot.Document{
			UserID: docsbottest.TestUserID, Status: docsbot.StatusPending, Kind: docsbot.KindPhoto,
			MediaGroupID: "alb", TgFileUniqueID: uid,
		}).ID)
	}
	return h, photos
}

// The token of the buttons is gone after a restart. They say that they no longer work,
// and the photos that wait for a category still wait.
func TestRestart_buttonsWithoutToken(t *testing.T) {
	t.Parallel()
	h, photos := pendingAlbum(t)
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	originals := maps.Clone(h.repo.Docs)

	for range 3 {
		h.bot.ProcessUpdate(ctx, callbackOn("conv:alb:aa00000000000000", 5))
		h.bot.ProcessUpdate(ctx, callbackOn("d:pn:"+string(photos[0])+":aa00000000000000", 5))
	}

	require.Equal(t, slices.Repeat([]string{converter.TextAlbumOld}, 6), h.texts)
	require.Zero(t, h.edits, "«Сохранить по отдельности» next to them still works")
	require.Empty(t, h.editMarkups)
	require.Empty(t, h.docs)
	require.Empty(t, h.downloads)
	require.Empty(t, h.repo.Events)
	require.Equal(t, originals, h.repo.Docs)
}

// A stored PDF is not linked to its photos any more after a restart: it gets its
// category all the same, and the photos wait on for theirs.
func TestRestart_pdfWithoutItsPhotos(t *testing.T) {
	t.Parallel()
	h, photos := pendingAlbum(t)
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	pdf := h.repo.Seed(docsbot.Document{
		UserID: docsbottest.TestUserID, Status: docsbot.StatusPending, Kind: docsbot.KindDocument, TgFileUniqueID: "res-uniq-0",
	}).ID

	h.bot.ProcessUpdate(ctx, callbackOn("d:cat:"+string(pdf)+":work", 6))

	require.Equal(t, docsbot.StatusSaved, h.repo.Docs[pdf].Status)
	require.Equal(t, map[docsbot.Status]int{docsbot.StatusPending: 2}, photosLeft(h))
	h.bot.ProcessUpdate(ctx, callbackOn("d:gpk:"+string(photos[0]), 5))
	h.bot.ProcessUpdate(ctx, callbackOn("d:ga:"+string(photos[0])+":passport", 5))
	require.Equal(t, map[docsbot.Status]int{docsbot.StatusSaved: 2}, photosLeft(h))
}
