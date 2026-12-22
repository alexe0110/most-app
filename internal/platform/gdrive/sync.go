package gdrive

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
)

// fileMeta is the part of a Drive file the sync operations care about.
type fileMeta struct {
	Name      string   `json:"name"`
	Parents   []string `json:"parents"`
	Trashed   bool     `json:"trashed"`
	OwnedByMe bool     `json:"ownedByMe"`
}

// Placement is where a file belongs: "<root>/<FolderName>" under Name.
type Placement struct {
	Account    string // opaque key of the connection's account for FolderCache ("" skips it)
	CacheKey   string // stable key for FolderCache (the category slug)
	FolderName string // human folder name under the root folder
	Name       string // desired file name
}

// Place puts the file into "<root>/<FolderName>" under the name, creating
// folders as needed and adding " (n)" if another file there has the name. A file
// already in place is left alone. It returns the file id, which Drive keeps
// across a move or rename.
func (s *Service) Place(ctx context.Context, userID, fileID string, to Placement) (string, error) {
	httpc, err := s.client(ctx, userID)
	if err != nil {
		return "", err
	}
	err = s.resolveAndPlace(ctx, httpc, userID, fileID, to)
	if errors.Is(err, errNotFound) && (folderSlot{userID, to.Account, to.CacheKey}).cached() {
		// A cached folder vanished between the alive-check and use (resolve or
		// the move into it): drop the cache and run once more (same recovery as
		// Upload). A file that is really gone fails getMeta on the second run.
		if derr := s.cache.DeleteFolderID(ctx, userID, to.Account, to.CacheKey); derr != nil {
			return "", fmt.Errorf("reset folder cache: %w", derr)
		}
		err = s.resolveAndPlace(ctx, httpc, userID, fileID, to)
	}
	if err != nil {
		return "", fileErr("drive place file", err)
	}
	return fileID, nil
}

// resolveAndPlace reads the file, resolves its folder and moves it there. A 404
// of the folder or of the update comes back as errNotFound for the caller's retry.
func (s *Service) resolveAndPlace(ctx context.Context, httpc *http.Client, userID, fileID string, to Placement) error {
	meta, err := s.getMeta(ctx, httpc, fileID)
	if err != nil {
		return err
	}
	target, err := s.resolveFolder(ctx, httpc, folderSlot{userID, to.Account, to.CacheKey}, to.FolderName)
	if err != nil {
		return err
	}
	return s.place(ctx, httpc, fileID, meta, target, to.Name)
}

// place moves the file into the folder target under a unique variant of name,
// in one update; a file already there under that name is left alone. A 404 on
// the update stays errNotFound: it may be the target folder (addParents) that
// vanished, not the file, so the caller resets the folder cache and retries.
func (s *Service) place(ctx context.Context, httpc *http.Client, fileID string, meta fileMeta, target, name string) error {
	if !meta.OwnedByMe {
		return ErrNotOwner
	}
	ctx, release, err := s.lockNames(ctx, target)
	if err != nil {
		return fmt.Errorf("lock placement names: %w", err)
	}
	defer release()
	final, err := s.uniqueName(ctx, httpc, target, name, fileID)
	if err != nil {
		return fmt.Errorf("pick file name: %w", err)
	}
	inPlace := len(meta.Parents) == 1 && meta.Parents[0] == target
	if inPlace && final == meta.Name {
		return nil
	}
	v := url.Values{}
	if !inPlace {
		v.Set("addParents", target)
		old := slices.DeleteFunc(slices.Clone(meta.Parents), func(p string) bool { return p == target })
		if len(old) > 0 {
			v.Set("removeParents", strings.Join(old, ","))
		}
	}
	return s.patch(ctx, httpc, "files.place", fileID, v.Encode(), map[string]any{"name": final})
}

// Exists reports whether the file is still in Drive: a 404 or a trashed file is
// gone (false, nil). A revoked grant or any other failure is an error, so the
// caller does not mistake an outage for a deleted file.
func (s *Service) Exists(ctx context.Context, userID, fileID string) (bool, error) {
	httpc, err := s.client(ctx, userID)
	if err != nil {
		return false, err
	}
	var meta struct {
		ID      string `json:"id"`
		Trashed bool   `json:"trashed"`
	}
	u := s.baseURL + "/drive/v3/files/" + url.PathEscape(fileID) + "?fields=id,trashed"
	err = s.do(ctx, "files.exists", httpc, http.MethodGet, u, "", nil, &meta)
	switch {
	case errors.Is(err, errNotFound):
		return false, nil
	case err != nil:
		return false, fmt.Errorf("drive check file: %w", err)
	}
	return !meta.Trashed, nil
}

// Trash moves the file to the Drive trash (never a permanent delete).
func (s *Service) Trash(ctx context.Context, userID, fileID string) error {
	httpc, err := s.client(ctx, userID)
	if err != nil {
		return err
	}
	if _, err := s.getMeta(ctx, httpc, fileID); err != nil {
		return err
	}
	if err := s.patch(ctx, httpc, "files.trash", fileID, "", map[string]any{"trashed": true}); err != nil {
		return fileErr("drive trash file", err)
	}
	return nil
}

// Replace overwrites the content of the file, keeping its id, name and folder.
func (s *Service) Replace(ctx context.Context, userID, fileID, mime string, data []byte) error {
	httpc, err := s.client(ctx, userID)
	if err != nil {
		return err
	}
	if _, err := s.getMeta(ctx, httpc, fileID); err != nil {
		return err
	}
	body, ct, err := multipartBody(map[string]any{}, mime, data)
	if err != nil {
		return err
	}
	u := s.baseURL + "/upload/drive/v3/files/" + url.PathEscape(fileID) + "?uploadType=multipart&fields=id"
	var out struct {
		ID string `json:"id"`
	}
	if err := s.do(ctx, "files.replace", httpc, http.MethodPatch, u, ct, body, &out); err != nil {
		return fileErr("drive replace", err)
	}
	return nil
}

func (s *Service) getMeta(ctx context.Context, httpc *http.Client, fileID string) (fileMeta, error) {
	var meta fileMeta
	u := s.baseURL + "/drive/v3/files/" + url.PathEscape(fileID) + "?fields=name,parents,trashed,ownedByMe"
	if err := s.do(ctx, "files.get", httpc, http.MethodGet, u, "", nil, &meta); err != nil {
		return fileMeta{}, fileErr("drive get file", err)
	}
	if meta.Trashed {
		// Trashed in the Drive UI: the file is gone as far as we are concerned.
		return fileMeta{}, ErrFileNotFound
	}
	if !meta.OwnedByMe {
		return fileMeta{}, ErrNotOwner
	}
	return meta, nil
}

// patch sends a JSON files.update; rawQuery is appended to the URL when set. A
// 404 stays errNotFound: the caller decides whether it is the file or a folder.
func (s *Service) patch(ctx context.Context, httpc *http.Client, op, fileID, rawQuery string, md map[string]any) error {
	body, err := json.Marshal(md)
	if err != nil {
		return fmt.Errorf("encode metadata: %w", err)
	}
	u := s.baseURL + "/drive/v3/files/" + url.PathEscape(fileID) + "?fields=id"
	if rawQuery != "" {
		u += "&" + rawQuery
	}
	var out struct {
		ID string `json:"id"`
	}
	err = s.do(ctx, op, httpc, http.MethodPatch, u, "application/json; charset=UTF-8", bytes.NewReader(body), &out)
	if err != nil {
		return fmt.Errorf("drive update file: %w", err)
	}
	return nil
}

// fileErr maps the internal 404 signal to ErrFileNotFound and wraps the rest.
func fileErr(msg string, err error) error {
	if errors.Is(err, errNotFound) {
		return ErrFileNotFound
	}
	return fmt.Errorf("%s: %w", msg, err)
}
