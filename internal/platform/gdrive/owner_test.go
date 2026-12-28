package gdrive

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/oauth"
)

func TestOwner(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		status  int // 0 = 200
		body    string
		clients Clients
		want    string
		wantErr error
		anyErr  bool // some error other than a missing file is expected
	}{
		{name: "owner", body: `{"owners":[{"permissionId":"perm-1"}]}`, want: "perm-1"},
		{name: "trashed is missing", body: `{"trashed":true,"owners":[{"permissionId":"perm-1"}]}`, wantErr: ErrFileTrashed},
		{name: "404 is missing", status: http.StatusNotFound, wantErr: ErrFileNotFound},
		{name: "401 is revoked", status: http.StatusUnauthorized, wantErr: ErrAccessRevoked},
		{name: "oauth revoked", clients: fakeClients{err: oauth.ErrAccessRevoked}, wantErr: ErrAccessRevoked},
		{name: "no owner tells nothing", body: `{"owners":[]}`, anyErr: true},
		{name: "two owners tell nothing", body: `{"owners":[{"permissionId":"a"},{"permissionId":"b"}]}`, anyErr: true},
		{name: "500 is an error", status: http.StatusInternalServerError, anyErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var request string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				request = r.Method + " " + r.URL.Path + "?" + r.URL.RawQuery
				if tt.status != 0 {
					w.WriteHeader(tt.status)
					return
				}
				_, _ = io.WriteString(w, tt.body)
			}))
			t.Cleanup(srv.Close)
			clients := tt.clients
			if clients == nil {
				clients = fakeClients{}
			}
			svc := New(clients, newFakeCache(), WithBaseURL(srv.URL))

			got, err := svc.Owner(context.Background(), "u1", "f1")

			switch {
			case tt.anyErr:
				require.Error(t, err)
				require.NotErrorIs(t, err, ErrFileNotFound)
			case tt.wantErr != nil:
				require.ErrorIs(t, err, tt.wantErr)
				require.Equal(t, errors.Is(tt.wantErr, ErrFileTrashed), errors.Is(err, ErrFileTrashed))
			default:
				require.NoError(t, err)
				require.Equal(t, "GET /drive/v3/files/f1?fields=owners(permissionId),trashed", request, "no names or emails are asked for")
			}
			require.Equal(t, tt.want, got)
		})
	}
}
