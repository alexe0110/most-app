package main

import (
	"context"
	"errors"
	"net/http"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/platform/gdrive"
	"github.com/alexe0110/most-app/internal/platform/oauth"
	"github.com/alexe0110/most-app/internal/platform/yadisk"
)

// oauthConn is the connection half of a docsbot.Storage, the same for every
// cloud: one oauth.Service per provider, with the bot fixed to docsbot.BotName.
type oauthConn struct{ oauth *oauth.Service }

func (c oauthConn) Connected(ctx context.Context, user docsbot.UserID) (bool, error) {
	return c.oauth.Connected(ctx, string(user), docsbot.BotName)
}

// Revoke best-effort revokes the user's access at the provider and marks the
// integration revoked locally even if the provider is unreachable.
func (c oauthConn) Revoke(ctx context.Context, user docsbot.UserID) error {
	return c.oauth.RevokeBestEffort(ctx, string(user), docsbot.BotName)
}

// Disconnect handles the user turning the cloud off: best-effort revoke at the
// provider and mark the integration disconnected (not revoked) locally.
func (c oauthConn) Disconnect(ctx context.Context, user docsbot.UserID) error {
	err := c.oauth.DisconnectBestEffort(ctx, string(user), docsbot.BotName)
	if errors.Is(err, oauth.ErrDisconnectSuperseded) {
		return docsbot.ErrStorageChanged
	}
	return err
}

// gdriveClients adapts oauth.Service to gdrive.Clients, fixing the bot to docsbot.BotName.
type gdriveClients struct{ oauth *oauth.Service }

func (c gdriveClients) Client(ctx context.Context, userID string) (*http.Client, error) {
	return c.oauth.Client(ctx, userID, docsbot.BotName)
}

// gdriveStorage implements docsbot.Storage over oauth (connection) and gdrive (files).
type gdriveStorage struct {
	oauthConn
	gd *gdrive.Service
}

func (d gdriveStorage) Upload(ctx context.Context, user docsbot.UserID, in docsbot.StorageUpload) (docsbot.RemoteFile, error) {
	f, err := d.gd.Upload(ctx, string(user), gdrive.Upload{
		CacheKey:   string(in.Category),
		FolderName: in.Category.FolderName(),
		Name:       in.Name,
		MIME:       in.MIME,
		Data:       in.Data,
		DocID:      in.DocID,
	})
	if err != nil {
		return docsbot.RemoteFile{}, storageErr(err)
	}
	return docsbot.RemoteFile{ID: f.ID}, nil
}

func (d gdriveStorage) Place(ctx context.Context, user docsbot.UserID, p docsbot.Placement) (string, error) {
	to := gdrive.Placement{CacheKey: string(p.Category), FolderName: p.Category.FolderName(), Name: p.Name}
	id, err := d.gd.Place(ctx, string(user), p.RemoteID, to)
	if err != nil {
		return "", storageErr(err)
	}
	return id, nil
}

func (d gdriveStorage) Trash(ctx context.Context, user docsbot.UserID, file docsbot.RemoteRef) error {
	return storageErr(d.gd.Trash(ctx, string(user), file.RemoteID))
}

func (d gdriveStorage) FileExists(ctx context.Context, user docsbot.UserID, file docsbot.Placement) (bool, error) {
	ok, err := d.gd.Exists(ctx, string(user), file.RemoteID)
	return ok, storageErr(err)
}

func (d gdriveStorage) Replace(ctx context.Context, user docsbot.UserID, r docsbot.Replacement) (docsbot.ReplacementResult, error) {
	return docsbot.ReplacementResult{}, storageErr(d.gd.Replace(ctx, string(user), r.RemoteID, r.MIME, r.Data))
}

// yadiskTokens adapts oauth.Service to yadisk.Tokens, fixing the bot to docsbot.BotName.
type yadiskTokens struct{ oauth *oauth.Service }

func (t yadiskTokens) AccessToken(ctx context.Context, userID string) (string, error) {
	return t.oauth.AccessToken(ctx, userID, docsbot.BotName)
}

// yadiskStorage implements docsbot.Storage over oauth (connection) and yadisk
// (files). The remote id is the file's path in the app folder.
type yadiskStorage struct {
	oauthConn
	yd *yadisk.Service
}

func (d yadiskStorage) Upload(ctx context.Context, user docsbot.UserID, in docsbot.StorageUpload) (docsbot.RemoteFile, error) {
	f, err := d.yd.Upload(ctx, string(user), yadisk.Upload{
		FolderName: in.Category.FolderName(),
		Name:       in.Name,
		MIME:       in.MIME,
		Data:       in.Data,
		DocID:      in.DocID,
	})
	if err != nil {
		return docsbot.RemoteFile{}, storageErr(err)
	}
	return docsbot.RemoteFile{ID: f.ID, NeedsPlacement: f.NeedsPlacement}, nil
}

func (d yadiskStorage) Place(ctx context.Context, user docsbot.UserID, p docsbot.Placement) (string, error) {
	to := yadisk.Placement{FolderName: p.Category.FolderName(), Name: p.Name, DocID: p.DocID}
	path, err := d.yd.Place(ctx, string(user), p.RemoteID, to)
	if err != nil {
		return "", storageErr(err)
	}
	return path, nil
}

func (d yadiskStorage) Trash(ctx context.Context, user docsbot.UserID, file docsbot.RemoteRef) error {
	return storageErr(d.yd.Trash(ctx, string(user), file.RemoteID, string(file.DocID)))
}

func (d yadiskStorage) FileExists(ctx context.Context, user docsbot.UserID, file docsbot.Placement) (bool, error) {
	to := yadisk.Placement{FolderName: file.Category.FolderName(), Name: file.Name, DocID: file.DocID}
	ok, err := d.yd.Exists(ctx, string(user), file.RemoteID, to)
	return ok, storageErr(err)
}

func (d yadiskStorage) Replace(ctx context.Context, user docsbot.UserID, r docsbot.Replacement) (docsbot.ReplacementResult, error) {
	to := yadisk.Placement{FolderName: r.Category.FolderName(), Name: r.Name, DocID: r.DocID}
	locator, err := d.yd.Replace(ctx, string(user), r.RemoteID, yadisk.Replacement{Placement: to, Data: r.Data})
	if err != nil {
		return docsbot.ReplacementResult{}, storageErr(err)
	}
	return docsbot.ReplacementResult{RemoteID: locator, Placed: true}, nil
}

// storageErr translates gdrive, yadisk and oauth errors into domain errors;
// others pass through.
func storageErr(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, gdrive.ErrAccessRevoked), errors.Is(err, yadisk.ErrAccessRevoked), errors.Is(err, oauth.ErrAccessRevoked):
		return docsbot.ErrStorageRevoked
	case errors.Is(err, gdrive.ErrAccessDisconnected), errors.Is(err, yadisk.ErrAccessDisconnected),
		errors.Is(err, oauth.ErrAccessDisconnected):
		return docsbot.ErrStorageDisconnected
	case errors.Is(err, gdrive.ErrStorageFull), errors.Is(err, yadisk.ErrStorageFull):
		return docsbot.ErrStorageFull
	case errors.Is(err, gdrive.ErrFileNotFound), errors.Is(err, yadisk.ErrFileNotFound):
		return docsbot.ErrRemoteMissing
	case errors.Is(err, yadisk.ErrIndependentCopy):
		return docsbot.ErrIndependentCopy
	case errors.Is(err, yadisk.ErrManual):
		return docsbot.ErrStorageManual
	}
	return err
}
