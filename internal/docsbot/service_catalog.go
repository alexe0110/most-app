package docsbot

import (
	"context"
	"fmt"
	"slices"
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
	card := cardOf(b, doc)
	if card.Reminder, err = s.cardReminder(ctx, user, id); err != nil {
		return Card{}, Binding{}, nil, err
	}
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

// cardOf is the card of doc with its copy placed relative to the binding.
func cardOf(b Binding, doc Document) Card {
	return Card{Doc: doc, Chosen: b.Provider, OtherAccount: b.Copy(doc) == CopyOtherAccount, Unverified: b.Copy(doc) == CopyUnverified}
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
// ok <-> missing accordingly (checkCopy). A failure of the check itself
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
	checked, err := s.checkCopy(ctx, user, card, b, storage)
	return checked.card, err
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
// document out of CatInbox records doc_organized. The target is a regular
// category: CatInbox only receives new files, so a stale or forged button
// never puts a sorted document back there.
func (s *Service) Recategorize(ctx context.Context, user UserID, id DocumentID, cat Category) (Card, error) {
	if !slices.Contains(AllCategories, cat) {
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
	if old.Category == CatInbox {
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
	expiries, err := s.countUpcoming(ctx, user)
	if err != nil {
		return Catalog{}, err
	}
	out := Catalog{NotInDrive: notInDrive, Expiries: expiries, Storage: active}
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

// Search finds one page (searchLimit) of saved documents matching query, best
// match first (SearchQuery); page is 1-based. A page past the last match, as a
// stale button after deletions asks for, shows the first page instead. The
// query is trimmed and cut to maxQueryRunes; a blank one is not searched
// (BlankQuery).
func (s *Service) Search(ctx context.Context, user UserID, query string, page int) (Found, error) {
	query = normalizeQuery(query)
	if query == "" {
		return Found{BlankQuery: true}, nil
	}
	// The upper bound keeps the offset in range; no user has more documents.
	page = clamp(page, 1, MaxDocumentsPerUser/searchLimit+1)
	docs, err := s.searchPage(ctx, user, query, page)
	if err == nil && len(docs) == 0 && page > 1 {
		page = 1
		docs, err = s.searchPage(ctx, user, query, page)
	}
	if err != nil {
		return Found{}, err
	}
	b, _, err := s.binding(ctx, user)
	if err != nil {
		return Found{}, err
	}
	return Found{
		Query: query, Docs: docs[:min(len(docs), searchLimit)], Storage: b.Cloud(), Account: b.Account,
		Page: page, More: len(docs) > searchLimit,
	}, nil
}

// searchPage reads one page of matches and one more, to tell whether more exist.
func (s *Service) searchPage(ctx context.Context, user UserID, query string, page int) ([]Document, error) {
	docs, err := s.repo.Search(ctx, user, newSearchQuery(query, searchLimit+1, (page-1)*searchLimit))
	if err != nil {
		return nil, fmt.Errorf("search documents: %w", err)
	}
	return docs, nil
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
