package main

import (
	"context"
	"crypto/md5" //nolint:gosec // the Disk reports md5 of the content; it is not a secret
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/docsbottest"
	"github.com/alexe0110/most-app/internal/platform/gdrive"
	"github.com/alexe0110/most-app/internal/platform/oauth"
	"github.com/alexe0110/most-app/internal/platform/yadisk"
)

type staticTokens struct{}

func (staticTokens) AccessToken(context.Context, string) (string, error) { return "tok", nil }

func (staticTokens) RenewAccessToken(context.Context, string, string) (string, error) {
	return "tok", nil
}

func TestYadiskStorage_carriesDocID(t *testing.T) {
	data := []byte("known content")
	sum := md5.Sum(data) //nolint:gosec // see import
	var writes atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			writes.Add(1)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"name": "a.pdf", "type": "file", "md5": hex.EncodeToString(sum[:]), "size": len(data),
			"custom_properties": map[string]string{"most_doc_id": "doc-1"},
		})
	}))
	defer server.Close()
	st := yadiskStorage{yd: yadisk.New(staticTokens{}, yadisk.WithBaseURL(server.URL))}
	category := docsbot.CatPassport
	locator := "app:/" + category.FolderName() + "/a.pdf"
	p := docsbot.Placement{DocID: "doc-1", RemoteID: locator, Category: category, Name: "a.pdf"}

	got, err := st.Place(t.Context(), "u1", p)
	require.NoError(t, err)
	require.Equal(t, locator, got)
	exists, err := st.FileExists(t.Context(), "u1", p)
	require.NoError(t, err)
	require.True(t, exists)
	r := docsbot.Replacement{DocID: p.DocID, RemoteID: locator, Category: category, Name: p.Name, Data: data}
	replaced, err := st.Replace(t.Context(), "u1", r)
	require.NoError(t, err)
	require.Equal(t, docsbot.ReplacementResult{RemoteID: locator, Placed: true}, replaced)

	p.DocID = "other"
	_, err = st.Place(t.Context(), "u1", p)
	require.ErrorIs(t, err, docsbot.ErrStorageManual)
	_, err = st.FileExists(t.Context(), "u1", p)
	require.ErrorIs(t, err, docsbot.ErrStorageManual)
	r.DocID = p.DocID
	_, err = st.Replace(t.Context(), "u1", r)
	require.ErrorIs(t, err, docsbot.ErrStorageManual)
	require.ErrorIs(t, st.Trash(t.Context(), "u1", docsbot.RemoteRef{DocID: "doc-1", RemoteID: locator}), docsbot.ErrStorageManual)
	require.Zero(t, writes.Load())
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
		{yadisk.ErrManual, docsbot.ErrStorageManual},
		{yadisk.ErrIndependentCopy, docsbot.ErrIndependentCopy},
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

func TestYandexSyncKeepsLocatorVerifiedAgainstReplacementBytes(t *testing.T) {
	const verifiedName, uncheckedName = "a.pdf", "a (1).pdf"
	content := []byte("replacement")
	sum := md5.Sum(content) //nolint:gosec // see import
	repo := docsbottest.NewFakeRepo()
	repo.Chosen = docsbot.ProviderYandex
	doc := repo.Seed(docsbot.Document{
		UserID: docsbottest.TestUserID, Status: docsbot.StatusSaved, Kind: docsbot.KindDocument,
		Category: docsbot.CatPassport, Title: "a", MIME: "application/pdf", BackupProvider: docsbot.ProviderYandex,
		BackupStatus: docsbot.BackupBackedUp, SyncStatus: docsbot.SyncPending, ContentDirty: true, RemoteID: "app:/old/a.pdf",
	})
	folder := "app:/" + doc.Category.FolderName()
	marked := func(name, digest string, size int) map[string]any {
		return map[string]any{
			"name": name, "type": "file", "md5": digest, "size": size,
			"custom_properties": map[string]string{"most_doc_id": string(doc.ID)},
		}
	}
	verified := marked(verifiedName, hex.EncodeToString(sum[:]), len(content))
	unchecked := marked(uncheckedName, "different", 2)
	var lists atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		var body any
		switch r.URL.Query().Get("path") {
		case folder:
			candidate := verified
			if lists.Add(1) > 1 {
				candidate = unchecked
			}
			body = map[string]any{"type": "dir", "_embedded": map[string]any{"items": []any{candidate}}}
		case folder + "/" + verifiedName:
			body = verified
		case folder + "/" + uncheckedName:
			body = unchecked
		default:
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_ = json.NewEncoder(w).Encode(body)
	}))
	defer server.Close()
	st := yadiskStorage{yd: yadisk.New(staticTokens{}, yadisk.WithBaseURL(server.URL))}
	svc := docsbottest.NewCloudsService(repo, docsbot.Storages{docsbot.ProviderYandex: st},
		docsbottest.Ports{Files: docsbottest.FakeFiles{Data: content, MIME: doc.MIME}, Syncs: &docsbottest.FakeSyncs{Repo: repo}})

	result, err := svc.SyncRemote(t.Context(), doc.UserID, doc.ID)

	require.NoError(t, err)
	require.Equal(t, docsbot.SyncOK, result.Doc.SyncStatus)
	require.Equal(t, folder+"/"+verifiedName, repo.Docs[doc.ID].RemoteID)
	require.EqualValues(t, 1, lists.Load())
}
