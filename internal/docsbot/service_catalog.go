package docsbot

import (
	"context"
	"fmt"
	"strings"
)

// Card returns one document's detail, scoped to the user. A document not in the
// cloud links to its category folder in the user's chosen cloud, where its upload
// goes. Folder links follow the chosen cloud, connected or not: a revoked grant
// leaves the folders where they are.
func (s *Service) Card(ctx context.Context, user UserID, id DocumentID) (Card, error) {
	doc, err := s.repo.DocumentByID(ctx, user, id)
	if err != nil {
		return Card{}, fmt.Errorf("load document: %w", err)
	}
	chosen, _, err := s.chosen(ctx, user)
	if err != nil {
		return Card{}, err
	}
	if doc.InDrive() {
		// The file may still sit in an older category folder until the sync worker
		// moves it, so link only to the file itself.
		return Card{Doc: doc, Chosen: chosen}, nil
	}
	folderID, err := s.categoryFolder(ctx, user, chosen, doc.Category)
	if err != nil {
		return Card{}, err
	}
	return Card{Doc: doc, CategoryFolderID: folderID, Chosen: chosen}, nil
}

// categoryFolder returns the cached id of the category's folder in provider, ""
// when it is not known or there is no cloud.
func (s *Service) categoryFolder(ctx context.Context, user UserID, provider Provider, cat Category) (string, error) {
	if provider == "" {
		return "", nil
	}
	id, _, err := s.folders.CategoryFolderID(ctx, user, provider, cat)
	if err != nil {
		return "", fmt.Errorf("category folder: %w", err)
	}
	return id, nil
}

// OpenCard is Card for a card the user opens from a list or search: when the
// document has a live remote file it also checks, at most once a minute and within
// remoteCheckTimeout, that the file still exists, and flips the sync status
// ok <-> missing accordingly. A failure of the check itself (network, timeout,
// revoked or disconnected storage) is not an error: the card stays as it is. A
// database error comes back together with the card read so far (Card.Doc.ID set),
// which the caller may still show; nothing is re-uploaded here.
func (s *Service) OpenCard(ctx context.Context, user UserID, id DocumentID) (Card, error) {
	card, err := s.Card(ctx, user, id)
	if err != nil {
		return Card{}, err
	}
	s.track(ctx, Event{User: user, Name: EventDocOpened})
	doc := card.Doc
	if !doc.InDrive() || doc.RemoteID == "" || (doc.SyncStatus != SyncOK && doc.SyncStatus != SyncMissing) {
		return card, nil
	}
	if !s.allowRemoteCheck(doc.ID) {
		return card, nil
	}
	active, err := s.activeCloud(ctx, user)
	if err != nil {
		return card, err
	}
	if active == "" || doc.BackupProvider != active {
		// A file outside the active cloud is not ours to check.
		return card, nil
	}
	checkCtx, cancel := context.WithTimeout(ctx, remoteCheckTimeout)
	defer cancel()
	exists, err := s.storages[active].FileExists(checkCtx, user, doc.RemoteID)
	if err != nil {
		return card, nil
	}

	from, to := SyncOK, SyncMissing
	if exists {
		from, to = SyncMissing, SyncOK
	}
	if doc.SyncStatus != from {
		return card, nil
	}
	moved, err := s.repo.TransitionSyncStatus(ctx, user, doc.ID, doc.RemoteID, from, to)
	if err != nil {
		return card, fmt.Errorf("transition sync status: %w", err)
	}
	if !moved {
		return card, nil
	}
	card.Doc.SyncStatus, card.Doc.SyncReason = to, ""
	return card, nil
}

// allowRemoteCheck reports whether the document's remote file may be checked now,
// and records the attempt. Entries older than the throttle window are dropped on
// the way, so the map does not grow without bound.
func (s *Service) allowRemoteCheck(id DocumentID) bool {
	now := s.now()
	s.checksMu.Lock()
	defer s.checksMu.Unlock()
	for k, t := range s.checks {
		if now.Sub(t) >= remoteCheckEvery {
			delete(s.checks, k)
		}
	}
	if _, recent := s.checks[id]; recent {
		return false
	}
	s.checks[id] = now
	return true
}

// Rename changes a document's title to a normalized, non-blank value of at most
// MaxTitleRunes runes: a longer title is refused (ErrTitleTooLong), not cut. The
// file of a document backed up to the active cloud is renamed by the sync worker.
func (s *Service) Rename(ctx context.Context, user UserID, id DocumentID, title string) (Card, error) {
	title = collapseTitle(title)
	if title == "" {
		return Card{}, ErrEmptyTitle
	}
	if len([]rune(title)) > MaxTitleRunes {
		return Card{}, ErrTitleTooLong
	}
	active, err := s.activeCloud(ctx, user)
	if err != nil {
		return Card{}, err
	}
	if _, err = s.syncs.SetTitle(ctx, user, id, title, active); err != nil {
		return Card{}, fmt.Errorf("rename document: %w", err)
	}
	return s.Card(ctx, user, id)
}

// Recategorize moves a document to another category. The file of a document
// backed up to the active cloud is moved by the sync worker; a file in no active
// cloud or another one stays in its old folder and the card says so.
func (s *Service) Recategorize(ctx context.Context, user UserID, id DocumentID, cat Category) (Card, error) {
	if !cat.Valid() {
		return Card{}, ErrUnknownCategory
	}
	old, err := s.repo.DocumentByID(ctx, user, id)
	if err != nil {
		return Card{}, fmt.Errorf("load document: %w", err)
	}
	active, err := s.activeCloud(ctx, user)
	if err != nil {
		return Card{}, err
	}
	if _, err = s.syncs.SetCategory(ctx, user, id, cat, active); err != nil {
		return Card{}, fmt.Errorf("recategorize document: %w", err)
	}
	card, err := s.Card(ctx, user, id)
	if err != nil {
		return Card{}, err
	}
	// Outside the active cloud nothing moves the file: it stays in its old folder.
	// The card links to the file itself, and the new category's folder would mislead.
	if card.Doc.InDrive() && (active == "" || card.Doc.BackupProvider != active) && old.Category != cat {
		card.FileInOldFolder = true
		card.CategoryFolderID = ""
	}
	return card, nil
}

// Delete removes a document, scoped to the user. The file of a document backed
// up to the active cloud is moved to the trash by a job queued with the row
// deletion; a file in no active cloud or another one stays and the result says
// so, naming that cloud.
func (s *Service) Delete(ctx context.Context, user UserID, id DocumentID) (Deleted, error) {
	active, err := s.activeCloud(ctx, user)
	if err != nil {
		return Deleted{}, err
	}
	// Read first only to name the cloud of a kept file: a document's cloud is set
	// once with its upload, so it cannot change before the deletion below.
	doc, err := s.repo.DocumentByID(ctx, user, id)
	if err != nil {
		return Deleted{}, fmt.Errorf("load document: %w", err)
	}
	// Whether the remote file is trashed is decided on the deleted row itself.
	kept, err := s.syncs.DeleteDocument(ctx, user, id, active)
	if err != nil {
		return Deleted{}, fmt.Errorf("delete document: %w", err)
	}
	if !kept {
		return Deleted{}, nil
	}
	return Deleted{RemoteKept: true, Provider: doc.BackupProvider}, nil
}

// Catalog lists the user's categories with counts. The 📥 banner (NotInDrive)
// is only meaningful once cloud storage is connected.
func (s *Service) Catalog(ctx context.Context, user UserID) (Catalog, error) {
	counts, err := s.repo.CategoryCounts(ctx, user)
	if err != nil {
		return Catalog{}, fmt.Errorf("category counts: %w", err)
	}
	active, err := s.activeCloud(ctx, user)
	if err != nil {
		return Catalog{}, err
	}
	var notInDrive int
	if active != "" {
		if notInDrive, err = s.repo.CountNotBackedUp(ctx, user); err != nil {
			return Catalog{}, fmt.Errorf("count not backed up: %w", err)
		}
	}
	return Catalog{Counts: foldCategoryCounts(counts), NotInDrive: notInDrive, Storage: active}, nil
}

// CategoryPage returns one page (pageSize) of a category, newest first. page is
// 1-based and clamped into range.
func (s *Service) CategoryPage(ctx context.Context, user UserID, cat Category, page int) (CategoryPage, error) {
	if !cat.Valid() {
		return CategoryPage{}, ErrUnknownCategory
	}
	total, err := s.categoryTotal(ctx, user, cat)
	if err != nil {
		return CategoryPage{}, err
	}
	pages := (total + pageSize - 1) / pageSize
	if pages == 0 {
		pages = 1
	}
	page = clamp(page, 1, pages)

	docs, err := s.repo.ListByCategory(ctx, user, cat, pageSize, (page-1)*pageSize)
	if err != nil {
		return CategoryPage{}, fmt.Errorf("list by category: %w", err)
	}
	chosen, active, err := s.clouds(ctx, user)
	if err != nil {
		return CategoryPage{}, err
	}
	folderID, err := s.categoryFolder(ctx, user, chosen, cat)
	if err != nil {
		return CategoryPage{}, err
	}
	return CategoryPage{
		Category: cat, Docs: docs, Page: page, Pages: pages, Total: total, Storage: active,
		FolderID: folderID, Chosen: chosen,
	}, nil
}

// Search finds up to searchLimit saved documents matching query. The query is
// trimmed and cut to maxQueryRunes; a blank one is not searched (BlankQuery).
func (s *Service) Search(ctx context.Context, user UserID, query string) (Found, error) {
	query = normalizeQuery(query)
	if query == "" {
		return Found{BlankQuery: true}, nil
	}
	docs, err := s.repo.Search(ctx, user, query, searchLimit)
	if err != nil {
		return Found{}, fmt.Errorf("search documents: %w", err)
	}
	active, err := s.activeCloud(ctx, user)
	if err != nil {
		return Found{}, err
	}
	return Found{Query: query, Docs: docs, Storage: active}, nil
}

// normalizeQuery trims a search query and cuts it to maxQueryRunes.
func normalizeQuery(query string) string {
	query = strings.TrimSpace(query)
	if r := []rune(query); len(r) > maxQueryRunes {
		query = strings.TrimSpace(string(r[:maxQueryRunes]))
	}
	return query
}

// categoryTotal reads the saved-document count for one category.
func (s *Service) categoryTotal(ctx context.Context, user UserID, cat Category) (int, error) {
	counts, err := s.repo.CategoryCounts(ctx, user)
	if err != nil {
		return 0, fmt.Errorf("category counts: %w", err)
	}
	for _, c := range foldCategoryCounts(counts) {
		if c.Category == cat {
			return c.Count, nil
		}
	}
	return 0, nil
}
