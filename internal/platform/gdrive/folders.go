package gdrive

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"time"

	"github.com/alexe0110/most-app/internal/platform/oauth"
)

// This file resolves the folders files go into: "<root>/<category folder>",
// the category folder cached per account.

// folderReservationTTL is how long a folder creation without a clear answer
// keeps another one from starting. Drive shows a folder it made long before
// that, and the queue's backoff outlasts it: the last attempt of a job comes
// about four minutes after the one before.
const folderReservationTTL = 2 * time.Minute

// errFolderPending means a folder may be on its way: its creation was sent
// recently and it is not in Drive yet. A later attempt will know.
var errFolderPending = errors.New("gdrive: folder creation unconfirmed")

// FolderCache caches resolved Drive folder ids per (user, account, cacheKey):
// a folder belongs to the Drive account it was found in. Declared here,
// implemented by the bot's postgres adapter over drive_folders.
type FolderCache interface {
	FolderID(ctx context.Context, userID, account, cacheKey string) (id string, ok bool, err error)
	SaveFolderID(ctx context.Context, userID, account, cacheKey, id string) error
	DeleteFolderID(ctx context.Context, userID, account, cacheKey string) error
	// FolderPending reports a folder creation reserved in the account and how
	// long ago that was.
	FolderPending(ctx context.Context, account, key string) (age time.Duration, ok bool, err error)
	ReserveFolder(ctx context.Context, user, account, key string) error
	ClearFolderPending(ctx context.Context, user, account, key string) error
}

// folderSlot is where a resolved folder id is cached: a user's account and a
// cache key. An empty key or account skips the cache: a connection whose
// account is not known yet must never find another account's folders.
type folderSlot struct {
	userID, account, key string
}

func (f folderSlot) cached() bool { return f.key != "" && f.account != "" }

// lockNames keeps name selection and the subsequent create or move together.
// Lock the destination folder: even different requested names can compete for
// the same suffixed variant. Standalone clients may have no shared locker.
func (s *Service) lockNames(ctx context.Context, folderID string) (context.Context, func(), error) {
	if s.folderLocker == nil {
		return ctx, func() {}, nil
	}
	return s.folderLocker.Acquire(ctx, "names:google:"+folderID)
}

// resolveFolder returns the id of "<root>/<folderName>", the category folder
// cached in slot; the root folder is never cached.
func (s *Service) resolveFolder(ctx context.Context, httpc *http.Client, slot folderSlot, folderName string) (string, error) {
	if s.folderLocker != nil {
		if slot.account == "" {
			// OAuth may have learned the account since the caller read its binding.
			// A new attempt will carry the verified key.
			return "", oauth.ErrAccountUnknown
		}
		// An unknown account may be the same as any known one. Serialize only
		// folder lookup/creation; upload and file placement have their own locks.
		workCtx, release, err := s.folderLocker.Acquire(ctx, "folder:google")
		if err != nil {
			return "", err
		}
		defer release()
		ctx = workCtx
	}
	rootID, err := s.ensureFolder(ctx, httpc, folderSlot{userID: slot.userID, account: slot.account}, s.rootFolder, "root")
	if err != nil {
		return "", fmt.Errorf("ensure root folder: %w", err)
	}
	id, err := s.ensureFolder(ctx, httpc, slot, folderName, rootID)
	if err != nil {
		return "", fmt.Errorf("ensure category folder: %w", err)
	}
	return id, nil
}

// ensureFolder resolves a folder id: cache, then lookup by name, then create.
// A slot that is not cached skips the cache.
func (s *Service) ensureFolder(ctx context.Context, httpc *http.Client, slot folderSlot, name, parentID string) (string, error) {
	if slot.cached() {
		id, ok, err := s.cache.FolderID(ctx, slot.userID, slot.account, slot.key)
		if err != nil {
			return "", fmt.Errorf("read folder cache: %w", err)
		}
		if ok {
			alive, err := s.folderAlive(ctx, httpc, id, parentID)
			if err != nil {
				return "", err
			}
			if alive {
				return id, nil
			}
			if err := s.cache.DeleteFolderID(ctx, slot.userID, slot.account, slot.key); err != nil {
				return "", fmt.Errorf("reset folder cache: %w", err)
			}
		}
	}

	id, err := s.findOrCreateFolder(ctx, httpc, slot, name, parentID)
	if err != nil {
		return "", err
	}
	if slot.cached() {
		if err := s.cache.SaveFolderID(ctx, slot.userID, slot.account, slot.key, id); err != nil {
			return "", fmt.Errorf("save folder cache: %w", err)
		}
	}
	return id, nil
}

// findOrCreateFolder reserves even the uncached root before a create call.
// The key is distinct from category slugs and includes the parent and name.
// The reservation goes once the outcome is known: the folder is there, or Drive
// refused to make it. Without a clear answer it stays for folderReservationTTL,
// so that attempts in between look for the folder and do not make a second one.
func (s *Service) findOrCreateFolder(ctx context.Context, httpc *http.Client, slot folderSlot, name, parentID string) (string, error) {
	id, err := s.findFolder(ctx, httpc, name, parentID)
	if err != nil {
		return "", err
	}
	// Tests and unguarded standalone clients can still resolve known folders.
	if s.folderLocker == nil {
		if id != "" {
			return id, nil
		}
		return s.createFolder(ctx, httpc, name, parentID)
	}
	key := fmt.Sprintf("!pending:%x", sha256.Sum256([]byte(slot.account+"\x00"+parentID+"\x00"+name)))
	age, pending, err := s.cache.FolderPending(ctx, slot.account, key)
	if err != nil {
		return "", err
	}
	if pending && (id != "" || age >= folderReservationTTL) {
		if err := s.cache.ClearFolderPending(ctx, slot.userID, slot.account, key); err != nil {
			return "", err
		}
		pending = false
	}
	if id != "" {
		return id, nil
	}
	if pending {
		return "", errFolderPending
	}
	if err := s.cache.ReserveFolder(ctx, slot.userID, slot.account, key); err != nil {
		return "", err
	}
	id, createErr := s.createFolder(ctx, httpc, name, parentID)
	if createErr != nil && !refused(createErr) {
		return "", createErr
	}
	if err := s.cache.ClearFolderPending(ctx, slot.userID, slot.account, key); err != nil {
		return "", errors.Join(createErr, err)
	}
	return id, createErr
}

// folderAlive reports whether a cached folder still exists and is not trashed.
func (s *Service) folderAlive(ctx context.Context, httpc *http.Client, id, parentID string) (bool, error) {
	var out struct {
		Trashed   bool     `json:"trashed"`
		OwnedByMe bool     `json:"ownedByMe"`
		Parents   []string `json:"parents"`
	}
	u := s.baseURL + "/drive/v3/files/" + url.PathEscape(id) + "?fields=id,trashed,ownedByMe,parents"
	err := s.do(ctx, "files.get", httpc, http.MethodGet, u, "", nil, &out)
	if errors.Is(err, errNotFound) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("drive get folder: %w", err)
	}
	return !out.Trashed && out.OwnedByMe && slices.Contains(out.Parents, parentID), nil
}

func (s *Service) findFolder(ctx context.Context, httpc *http.Client, name, parentID string) (string, error) {
	q := fmt.Sprintf("name='%s' and mimeType='%s' and '%s' in parents and trashed=false and 'me' in owners",
		escapeQuery(name), folderMIME, parentID)
	files, err := s.list(ctx, httpc, q, "createdTime")
	if err != nil {
		return "", fmt.Errorf("drive find folder: %w", err)
	}
	if len(files) == 0 {
		return "", nil
	}
	return files[0], nil
}

func (s *Service) createFolder(ctx context.Context, httpc *http.Client, name, parentID string) (string, error) {
	body, err := json.Marshal(map[string]any{
		"name":     name,
		"mimeType": folderMIME,
		"parents":  []string{parentID},
	})
	if err != nil {
		return "", fmt.Errorf("encode folder: %w", err)
	}
	var out struct {
		ID string `json:"id"`
	}
	err = s.do(ctx, "files.create", httpc, http.MethodPost, s.baseURL+"/drive/v3/files?fields=id",
		"application/json; charset=UTF-8", bytes.NewReader(body), &out)
	if err != nil {
		return "", fmt.Errorf("drive create folder: %w", err)
	}
	if out.ID == "" {
		return "", errors.New("drive create folder: no id in the answer")
	}
	return out.ID, nil
}
