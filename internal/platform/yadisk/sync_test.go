package yadisk

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/oauth"
)

func requireNoMutations(t *testing.T, d *fakeDisk) {
	t.Helper()
	for _, call := range []string{"POST /v1/disk/resources/move", "PATCH /v1/disk/resources", "DELETE /v1/disk/resources"} {
		require.Zero(t, d.count(call), call)
	}
}

func dest() Placement {
	return Placement{FolderName: "Паспорт и ID", Name: "scan.pdf", DocID: "d1"}
}

func TestExists_ownership(t *testing.T) {
	for _, tt := range []struct {
		name, kind, mark string
		absent, found    bool
		want             error
	}{
		{"present and matching", "file", "d1", false, true, nil},
		{"absent", "", "", true, false, nil},
		{"missing file type", "", "d1", false, false, errUnverified},
		{"unmarked file", "file", "", false, false, errUnverified},
		{"foreign mark", "file", "other", false, false, errConflicting},
		{"directory with mark", "dir", "d1", false, false, errConflicting},
	} {
		t.Run(tt.name, func(t *testing.T) {
			d, to := newFakeDisk(t), dest()
			locator := filePath(to.FolderName, to.Name)
			if !tt.absent {
				d.addFile(locator, []byte("bytes"), tt.mark)
				d.file(locator).kind = tt.kind
			}
			exists, err := d.svc().Exists(t.Context(), "u", locator, to)
			require.ErrorIs(t, err, tt.want)
			require.Equal(t, tt.found, exists)
			requireNoMutations(t, d)
		})
	}
}

func TestPlace_andReplaceAreReadOnly(t *testing.T) {
	d, to := newFakeDisk(t), dest()
	locator := filePath(to.FolderName, to.Name)
	body := []byte("bytes")
	d.addFile(locator, body, to.DocID)

	got, err := d.svc().Place(t.Context(), "u", locator, to)
	require.NoError(t, err)
	require.Equal(t, locator, got)
	replaced, err := d.svc().Replace(t.Context(), "u", locator, Replacement{Placement: to, Data: body})
	require.NoError(t, err)
	require.Equal(t, locator, replaced)

	_, err = d.svc().Place(t.Context(), "u", locator, Placement{FolderName: to.FolderName, Name: "renamed.pdf", DocID: to.DocID})
	require.ErrorIs(t, err, errMutation)
	_, err = d.svc().Replace(t.Context(), "u", locator, Replacement{Placement: to, Data: []byte("new")})
	require.ErrorIs(t, err, ErrManual)
	require.ErrorIs(t, d.svc().Trash(t.Context(), "u", locator, to.DocID), errMutation)
	require.Equal(t, body, d.file(locator).data)
	require.Zero(t, d.count("GET /v1/disk/resources/upload"))
	require.Zero(t, d.count("PUT /v1/disk/resources"))
	requireNoMutations(t, d)
}

func TestPlace_recoversOnlyUniqueMarkedTarget(t *testing.T) {
	d, to := newFakeDisk(t), dest()
	body := []byte("bytes")
	locator := filePath(to.FolderName, to.Name)
	d.addFile(locator, body, to.DocID)
	stale := filePath("Другое", "old.pdf")

	got, err := d.svc().Place(t.Context(), "u", stale, to)
	require.NoError(t, err)
	require.Equal(t, locator, got)
	replaced, err := d.svc().Replace(t.Context(), "u", stale, Replacement{Placement: to, Data: body})
	require.NoError(t, err)
	require.Equal(t, locator, replaced)

	d.addFile(filePath(to.FolderName, nameVariant(to.Name, 1)), body, to.DocID)
	_, err = d.svc().Place(t.Context(), "u", stale, to)
	require.ErrorIs(t, err, errAmbiguous)
	requireNoMutations(t, d)
}

func TestTrash_withoutEvidence(t *testing.T) {
	d := newFakeDisk(t)
	s := d.svc()
	require.ErrorIs(t, s.Trash(t.Context(), "u", "app:/Категория/file.pdf", ""), errUnverified)
	require.ErrorIs(t, s.Trash(t.Context(), "u", "disk:/secret/file.pdf", "d1"), errUnverified)
	require.ErrorIs(t, s.Trash(t.Context(), "u", "app:/../file.pdf", "d1"), errUnverified)
	require.Zero(t, d.count("GET /v1/disk/resources"))
	require.ErrorIs(t, s.Trash(t.Context(), "u", "app:/Категория/file.pdf", "d1"), ErrFileNotFound)
	requireNoMutations(t, d)
}

func TestSyncOps_readErrors(t *testing.T) {
	for _, tt := range []struct {
		status int
		want   error
	}{
		{http.StatusUnauthorized, ErrAccessRevoked},
		{http.StatusBadRequest, ErrManual},
		{http.StatusForbidden, ErrManual},
		{http.StatusTooManyRequests, nil},
		{http.StatusServiceUnavailable, nil},
	} {
		d, to := newFakeDisk(t), dest()
		d.fail["GET /v1/disk/resources"] = tt.status
		ok, err := d.svc().Exists(t.Context(), "u", filePath(to.FolderName, to.Name), to)
		require.False(t, ok)
		if tt.want == nil {
			require.Error(t, err)
			require.NotErrorIs(t, err, ErrManual)
		} else {
			require.ErrorIs(t, err, tt.want)
		}
		requireNoMutations(t, d)
	}
	d, to := newFakeDisk(t), dest()
	s := New(fakeTokens{err: oauth.ErrAccessDisconnected}, WithBaseURL(d.url))
	_, err := s.Place(t.Context(), "u", filePath(to.FolderName, to.Name), to)
	require.ErrorIs(t, err, ErrAccessDisconnected)
	require.Zero(t, d.count("GET /v1/disk/resources"))
}
