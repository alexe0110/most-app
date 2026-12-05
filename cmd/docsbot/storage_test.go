package main

import (
	"context"
	"crypto/md5" //nolint:gosec // the Disk reports md5 of the content; it is not a secret
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/platform/gdrive"
	"github.com/alexe0110/most-app/internal/platform/oauth"
	"github.com/alexe0110/most-app/internal/platform/yadisk"
)

type staticTokens struct{}

func (staticTokens) AccessToken(context.Context, string) (string, error) { return "tok", nil }

// fakeDisk is a Yandex Disk API in which the source file of a move is gone and
// the target holds a file marked with markedDocID; it records label requests.
type fakeDisk struct {
	mu          sync.Mutex
	markedDocID string
	data        []byte
	patched     []string
	srv         *httptest.Server
}

func newFakeDisk(t *testing.T, markedDocID string, data []byte) *fakeDisk {
	t.Helper()
	d := &fakeDisk{markedDocID: markedDocID, data: data}
	d.srv = httptest.NewServer(http.HandlerFunc(d.serve))
	t.Cleanup(d.srv.Close)
	return d
}

func (d *fakeDisk) serve(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	switch {
	case r.Method == http.MethodPost && r.URL.Path == "/v1/disk/resources/move":
		w.WriteHeader(http.StatusNotFound)
	case r.Method == http.MethodPut && r.URL.Path == "/v1/disk/resources":
		w.WriteHeader(http.StatusCreated)
	case r.Method == http.MethodGet && r.URL.Path == "/v1/disk/resources/upload":
		_ = json.NewEncoder(w).Encode(map[string]string{"href": d.srv.URL + "/put"})
	case r.URL.Path == "/put":
		w.WriteHeader(http.StatusCreated)
	case r.Method == http.MethodPatch:
		body, _ := io.ReadAll(r.Body)
		d.mu.Lock()
		d.patched = append(d.patched, string(body))
		d.mu.Unlock()
		_, _ = io.WriteString(w, `{"name":"f"}`)
	case r.Method == http.MethodGet:
		sum := md5.Sum(d.data) //nolint:gosec // see import
		_ = json.NewEncoder(w).Encode(map[string]any{
			"name": "f", "md5": hex.EncodeToString(sum[:]), "size": len(d.data),
			"custom_properties": map[string]string{"most_doc_id": d.markedDocID},
		})
	default:
		w.WriteHeader(http.StatusInternalServerError)
	}
}

// The document id reaches the Disk through both Storage methods that need it.
func TestYadiskStorage_carriesDocID(t *testing.T) {
	t.Run("place finds the file an interrupted move left", func(t *testing.T) {
		disk := newFakeDisk(t, "doc-1", nil)
		st := yadiskStorage{yd: yadisk.New(staticTokens{}, yadisk.WithBaseURL(disk.srv.URL))}
		p := docsbot.Placement{RemoteID: "app:/old/a.pdf", Category: docsbot.CatPassport, Name: "a.pdf"}

		p.DocID = "doc-1"
		got, err := st.Place(t.Context(), "u1", p)
		require.NoError(t, err)
		require.Contains(t, got, "a.pdf")

		p.DocID = ""
		_, err = st.Place(t.Context(), "u1", p)
		require.ErrorIs(t, err, docsbot.ErrRemoteMissing, "without the id the moved file cannot be recognised")
	})
	t.Run("replace labels the file with it", func(t *testing.T) {
		data := []byte("new content")
		disk := newFakeDisk(t, "", data)
		st := yadiskStorage{yd: yadisk.New(staticTokens{}, yadisk.WithBaseURL(disk.srv.URL))}

		require.NoError(t, st.Replace(t.Context(), "u1", docsbot.Replacement{DocID: "doc-9", RemoteID: "app:/x/a.pdf", MIME: "application/pdf", Data: data}))

		require.Len(t, disk.patched, 1)
		require.Contains(t, disk.patched[0], "doc-9")
	})
}

func TestStorageErr(t *testing.T) {
	plain := errors.New("503")
	tests := []struct {
		in   error
		want error
	}{
		{nil, nil},
		{gdrive.ErrAccessRevoked, docsbot.ErrStorageRevoked},
		{yadisk.ErrAccessRevoked, docsbot.ErrStorageRevoked},
		{oauth.ErrAccessRevoked, docsbot.ErrStorageRevoked},
		{gdrive.ErrAccessDisconnected, docsbot.ErrStorageDisconnected},
		{yadisk.ErrAccessDisconnected, docsbot.ErrStorageDisconnected},
		{oauth.ErrAccessDisconnected, docsbot.ErrStorageDisconnected},
		{gdrive.ErrStorageFull, docsbot.ErrStorageFull},
		{yadisk.ErrStorageFull, docsbot.ErrStorageFull},
		{gdrive.ErrFileNotFound, docsbot.ErrRemoteMissing},
		{fmt.Errorf("yadisk move: %w", yadisk.ErrFileNotFound), docsbot.ErrRemoteMissing},
		{plain, plain},
	}
	for _, tt := range tests {
		name := "nil"
		if tt.in != nil {
			name = strings.ReplaceAll(tt.in.Error(), " ", "_")
		}
		t.Run(name, func(t *testing.T) {
			require.ErrorIs(t, storageErr(tt.in), tt.want)
		})
	}
}
