package docsbot

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// Card returns one document's detail, scoped to the user. A document not in the
// cloud links to its category folder in the user's chosen cloud, where its upload
// goes. Folder links follow the chosen cloud, connected or not: a revoked grant
// leaves the folders where they are.
func (s *Service) Card(ctx context.Context, user UserID, id DocumentID) (Card, error) {
	card, _, _, err := s.card(ctx, user, id)
	return card, err
}

// card is Card with the binding it was read under and the chosen cloud's storage.
func (s *Service) card(ctx context.Context, user UserID, id DocumentID) (Card, Binding, Storage, error) {
	doc, err := s.repo.DocumentByID(ctx, user, id)
	if err != nil {
		return Card{}, Binding{}, nil, fmt.Errorf("load document: %w", err)
	}
	b, storage, err := s.binding(ctx, user)
	if err != nil {
		return Card{}, Binding{}, nil, err
	}
	card := Card{Doc: doc, Chosen: b.Provider, OtherAccount: b.Copy(doc) == CopyOtherAccount, Unverified: b.Copy(doc) == CopyUnverified}
	if doc.InDrive() || doc.BackupReason.Manual() {
		// The file may still sit in an older category folder until the sync worker
		// moves it, so link only to the file itself.
		return card, b, storage, nil
	}
	if card.CategoryFolderID, err = s.categoryFolder(ctx, user, b, doc.Category); err != nil {
		return Card{}, Binding{}, nil, err
	}
	return card, b, storage, nil
}

// categoryFolder returns the cached id of the category's folder in the chosen
// cloud's account, "" when it is not known or there is no cloud.
func (s *Service) categoryFolder(ctx context.Context, user UserID, b Binding, cat Category) (string, error) {
	if b.Provider == "" {
		return "", nil
	}
	id, _, err := s.folders.CategoryFolderID(ctx, user, b.Provider, b.Account, cat)
	if err != nil {
		return "", fmt.Errorf("category folder: %w", err)
	}
	return id, nil
}

// OpenCard is Card for a card the user opens from a list or search: when the
// document has a live remote file it also checks, at most once a minute and within
// remoteCheckTimeout, that the file still exists, and flips the sync status
// ok <-> missing accordingly. An unverified Google copy is checked by its owner
// instead, which also records whose it is. A copy in another account is not
// checked: the connection cannot see it. A failure of the check itself
// (network, timeout, revoked or disconnected storage) is not an error: the card
// stays as it is. A database error comes back together with the card read so
// far (Card.Doc.ID set), which the caller may still show; nothing is
// re-uploaded here.
func (s *Service) OpenCard(ctx context.Context, user UserID, id DocumentID) (Card, error) {
	card, b, storage, err := s.card(ctx, user, id)
	if err != nil {
		return Card{}, err
	}
	s.track(ctx, Event{User: user, Name: EventDocOpened})
	doc := card.Doc
	if doc.SyncReason == SyncReasonUncertain || doc.SyncReason == SyncReasonInFlight {
		return card, nil
	}
	recoverable := doc.BackupProvider == ProviderGoogle && doc.SyncStatus == SyncFailed &&
		(needsProof(b, doc) || doc.SyncReason == SyncReasonManual)
	if !doc.InDrive() || doc.RemoteID == "" || (doc.SyncStatus != SyncOK && doc.SyncStatus != SyncMissing && !recoverable) {
		return card, nil
	}
	if !b.Acts(doc) || !s.allowRemoteCheck(doc.ID, b) {
		// A file outside the active cloud or its account is not ours to check.
		return card, nil
	}
	ctx = WithBinding(ctx, b)
	if b.Provider == ProviderYandex && b.Copy(doc) != CopyOwn {
		return card, nil
	}
	if needsProof(b, doc) || recoverable {
		return s.checkOwner(ctx, user, card, b, storage)
	}
	checkCtx, cancel := context.WithTimeout(ctx, remoteCheckTimeout)
	defer cancel()
	exists, err := storage.FileExists(checkCtx, user, remotePlacement(doc))
	if err != nil && !errors.Is(err, ErrStorageManual) {
		return card, nil
	}
	to, reason := SyncMissing, ""
	switch {
	case errors.Is(err, ErrStorageManual):
		to, reason = SyncFailed, SyncReasonManual
	case exists && doc.ContentDirty:
		return card, nil
	case exists:
		to = SyncOK
	}
	return s.moveCardSync(ctx, user, card, b, to, reason)
}

// checkOwner is OpenCard's check of an unverified Google copy: its owner,
// within remoteCheckTimeout. The owner's account is recorded on the copy;
// another account's copy is shown as such, never as missing. A gone file is
// missing as with FileExists.
func (s *Service) checkOwner(ctx context.Context, user UserID, card Card, b Binding, storage Storage) (Card, error) {
	checkCtx, cancel := context.WithTimeout(ctx, remoteCheckTimeout)
	defer cancel()
	own, err := s.proveCopy(checkCtx, user, b, storage, card.Doc)
	switch {
	case errors.Is(err, ErrRemoteMissing):
		return s.moveCardSync(ctx, user, card, b, SyncMissing, "")
	case err != nil:
		return card, nil
	case !own:
		card.Unverified = false
		card.OtherAccount = true
		return card, nil
	}
	card.Unverified = false
	if card.Doc.SyncStatus == SyncFailed && card.Doc.SyncReason == SyncReasonManual {
		// The owner has now been verified. Keep the dirty content and let the
		// user explicitly retry the failed sync.
		moved, err := s.transitionSync(ctx, user, b, card.Doc, SyncFailed, "")
		if errors.Is(err, ErrBindingChanged) {
			return card, nil
		}
		if err != nil {
			return card, err
		}
		if moved {
			card.Doc.SyncReason = ""
		}
		return card, nil
	}
	return s.moveCardSync(ctx, user, card, b, SyncOK, "")
}

// moveCardSync applies a check's verdict to the card's document, fenced like
// transitionSync: ok <-> missing, or to manual from whatever the card read.
func (s *Service) moveCardSync(ctx context.Context, user UserID, card Card, b Binding, to SyncStatus, reason string) (Card, error) {
	doc := card.Doc
	from := SyncOK
	switch {
	case reason == SyncReasonManual:
		from = doc.SyncStatus
	case to == SyncOK:
		from = SyncMissing
	}
	if doc.SyncStatus != from {
		return card, nil
	}
	moved, err := s.transitionSync(ctx, user, b, doc, to, reason)
	if errors.Is(err, ErrBindingChanged) {
		return card, nil
	}
	if err != nil || !moved {
		return card, err
	}
	card.Doc.SyncStatus, card.Doc.SyncReason = to, reason
	return card, nil
}

// allowRemoteCheck reports whether the document's remote file may be checked now,
// and records the attempt. Entries older than the throttle window are dropped on
// the way, so the map does not grow without bound.
type remoteCheckKey struct {
	id      DocumentID
	binding Binding
}

func (s *Service) allowRemoteCheck(id DocumentID, b Binding) bool {
	key := remoteCheckKey{id: id, binding: b}
	now := s.now()
	s.checksMu.Lock()
	defer s.checksMu.Unlock()
	for k, t := range s.checks {
		if now.Sub(t) >= remoteCheckEvery {
			delete(s.checks, k)
		}
	}
	if _, recent := s.checks[key]; recent {
		return false
	}
	if len(s.checks) >= MaxDocumentsPerUser {
		return false
	}
	s.checks[key] = now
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
	b, _, err := s.binding(ctx, user)
	if err != nil {
		return Card{}, err
	}
	if _, err = s.syncs.SetTitle(ctx, user, id, title, b); err != nil {
		return Card{}, fmt.Errorf("rename document: %w", err)
	}
	return s.Card(ctx, user, id)
}

// Recategorize moves a document to another category. The file of a document
// backed up to the active cloud is moved by the sync worker; a file in no active
// cloud or another one stays in its old folder and the card says so. Moving a
// document out of CatInbox records doc_organized.
func (s *Service) Recategorize(ctx context.Context, user UserID, id DocumentID, cat Category) (Card, error) {
	if !cat.Valid() {
		return Card{}, ErrUnknownCategory
	}
	old, err := s.repo.DocumentByID(ctx, user, id)
	if err != nil {
		return Card{}, fmt.Errorf("load document: %w", err)
	}
	b, _, err := s.binding(ctx, user)
	if err != nil {
		return Card{}, err
	}
	if _, err = s.syncs.SetCategory(ctx, user, id, cat, b); err != nil {
		return Card{}, fmt.Errorf("recategorize document: %w", err)
	}
	if old.Category == CatInbox && cat != CatInbox {
		s.track(ctx, Event{User: user, Name: EventDocOrganized, Props: EventProps{Category: cat}})
	}
	card, err := s.Card(ctx, user, id)
	if err != nil {
		return Card{}, err
	}
	// Outside the active cloud or its account nothing moves the file: it stays
	// in its old folder. The card links to the file itself, and the new
	// category's folder would mislead.
	if card.Doc.InDrive() && !b.Acts(old) && old.Category != cat {
		card.FileInOldFolder = true
		card.CategoryFolderID = ""
	}
	return card, nil
}

// Delete removes a document, scoped to the user. The file of a document backed
// up to the active cloud is moved to the trash by a job queued with the row
// deletion; a file in no active cloud, another one or another account stays
// and the result says so, naming that cloud.
func (s *Service) Delete(ctx context.Context, user UserID, id DocumentID) (Deleted, error) {
	b, _, err := s.binding(ctx, user)
	if err != nil {
		return Deleted{}, err
	}
	deleted, err := s.syncs.DeleteDocument(WithBinding(ctx, b), user, id, b)
	if err != nil {
		return Deleted{}, fmt.Errorf("delete document: %w", err)
	}
	return deleted, nil
}

// Catalog lists the user's categories with counts. The 📥 banner (NotInDrive)
// is only meaningful once cloud storage is connected.
func (s *Service) Catalog(ctx context.Context, user UserID) (Catalog, error) {
	counts, err := s.repo.CategoryCounts(ctx, user)
	if err != nil {
		return Catalog{}, fmt.Errorf("category counts: %w", err)
	}
	b, _, err := s.binding(ctx, user)
	if err != nil {
		return Catalog{}, err
	}
	active := b.Cloud()
	var notInDrive int
	if active != "" {
		if notInDrive, err = s.repo.CountNotBackedUp(ctx, user); err != nil {
			return Catalog{}, fmt.Errorf("count not backed up: %w", err)
		}
	}
	out := Catalog{NotInDrive: notInDrive, Storage: active}
	for _, cc := range foldCategoryCounts(counts) {
		if cc.Category == CatInbox {
			out.Inbox = cc.Count
			continue
		}
		out.Counts = append(out.Counts, cc)
	}
	return out, nil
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
	b, _, err := s.binding(ctx, user)
	if err != nil {
		return CategoryPage{}, err
	}
	folderID, err := s.categoryFolder(ctx, user, b, cat)
	if err != nil {
		return CategoryPage{}, err
	}
	return CategoryPage{
		Category: cat, Docs: docs, Page: page, Pages: pages, Total: total, Storage: b.Cloud(),
		FolderID: folderID, Chosen: b.Provider, Account: b.Account,
	}, nil
}

// Search finds up to searchLimit saved documents matching query, best match
// first (SearchQuery). The query is trimmed and cut to maxQueryRunes; a blank
// one is not searched (BlankQuery).
func (s *Service) Search(ctx context.Context, user UserID, query string) (Found, error) {
	query = normalizeQuery(query)
	if query == "" {
		return Found{BlankQuery: true}, nil
	}
	docs, err := s.repo.Search(ctx, user, newSearchQuery(query, searchLimit, 0))
	if err != nil {
		return Found{}, fmt.Errorf("search documents: %w", err)
	}
	b, _, err := s.binding(ctx, user)
	if err != nil {
		return Found{}, err
	}
	return Found{Query: query, Docs: docs, Storage: b.Cloud(), Account: b.Account}, nil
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
