package docsbot

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// Receive stores a freshly sent file as pending and asks for a category. A file
// already saved returns AlreadySaved; a still-pending one re-asks the category,
// whatever the limits, and waits for it anew with the album it came with now
// (Repo.Admit). The duplicate check, the limits and the insert are one
// Repo.Admit under the owner's lock: parallel sends cannot overshoot a limit,
// and a separate lookup first would only add a round trip for every new file.
func (s *Service) Receive(ctx context.Context, in IncomingFile) (Reply, error) {
	in.Title = NormalizeTitle(in.Title)
	adm, err := s.repo.Admit(ctx, in, s.intakeLimits())
	if err != nil {
		return nil, fmt.Errorf("admit document: %w", err)
	}
	switch adm.Outcome {
	case AdmissionCreated:
		return NeedCategory{Doc: adm.Doc}, nil
	case AdmissionDuplicate:
		return replyForExisting(adm.Doc), nil
	case AdmissionQuota:
		return QuotaExceeded{}, nil
	case AdmissionRateLimited:
		return RateLimited{}, nil
	case AdmissionTooManyPending:
		return TooManyPending{}, nil
	}
	return nil, fmt.Errorf("admit document: unknown outcome %q", adm.Outcome)
}

// replyForExisting answers a file the user already has: AlreadySaved once it is
// categorized, otherwise the category question again.
func replyForExisting(doc Document) Reply {
	if doc.Status == StatusSaved {
		return AlreadySaved{Doc: doc}
	}
	return NeedCategory{Doc: doc}
}

// DiscardAlbum deletes the still-pending originals of a saved PDF and returns the
// number removed. The PDF offer may represent only part of the album.
func (s *Service) DiscardAlbum(ctx context.Context, user UserID, group string, offered []DocumentID) (int, error) {
	if group == "" || len(offered) == 0 {
		return 0, nil
	}
	n, err := s.repo.DeletePendingAlbumDocuments(ctx, user, group, offered)
	if err != nil {
		return 0, fmt.Errorf("discard pending album documents: %w", err)
	}
	return n, nil
}

// albumNumberRunes is the room " (10)" takes after an album title: Telegram
// albums hold up to ten files.
const albumNumberRunes = len(" (10)")

// PendingAlbum lists the documents of an album that still wait for a category:
// what ChooseCategoryGroup saves. Without an album there are none.
func (s *Service) PendingAlbum(ctx context.Context, user UserID, group string) ([]Document, error) {
	if group == "" {
		return nil, nil
	}
	docs, err := s.repo.PendingByMediaGroup(ctx, user, group)
	if err != nil {
		return nil, fmt.Errorf("list album: %w", err)
	}
	return docs, nil
}

// TitleAlbum names the given documents of an album, those still pending, after its
// caption: "caption (1)", "caption (2)", ... in the given order, with the extensions
// their content types do not give. A blank caption changes nothing. The base is cut so
// the numbered title still fits MaxTitleRunes.
func (s *Service) TitleAlbum(ctx context.Context, user UserID, group, caption string, ordered []Document) error {
	base := NormalizeTitle(caption)
	if group == "" || base == "" || len(ordered) == 0 {
		return nil
	}
	parts, room := make([]AlbumPart, len(ordered)), MaxTitleRunes-albumNumberRunes
	for i, doc := range ordered {
		parts[i] = AlbumPart{ID: doc.ID, Ext: ownExt(doc)}
		room = min(room, MaxTitleRunes-albumNumberRunes-len(parts[i].Ext)) // extensions are ASCII
	}
	if r := []rune(base); len(r) > room {
		base = strings.TrimSpace(string(r[:room]))
	}
	if err := s.repo.NumberPendingAlbum(ctx, user, group, base, parts); err != nil {
		return fmt.Errorf("number album: %w", err)
	}
	return nil
}

// scanTitle names the PDF of an album without a caption; its date follows.
const scanTitle = "Скан"

// AlbumPDFTitle is the title of an album's PDF: the album's caption, else «Скан» with
// today's date in the service's time zone.
func (s *Service) AlbumPDFTitle(caption string) string {
	if title := NormalizeTitle(caption); title != "" {
		return title
	}
	return scanTitle + " " + s.now().In(s.loc).Format("02.01.2006")
}

// PurgeResult counts what one purge removed.
type PurgeResult struct {
	// Pending is the documents nobody categorized in time.
	Pending int
	// StatusMessages is the closed status messages past the same TTL.
	StatusMessages int
}

// PurgeStalePending deletes pending documents nobody categorized within the TTL
// and the status messages closed longer ago than that, and counts both. It is
// the purge_pending job's use case; on error the result keeps what was done.
func (s *Service) PurgeStalePending(ctx context.Context) (PurgeResult, error) {
	cutoff := s.now().Add(-PendingTTL)
	var res PurgeResult
	var err error
	if res.Pending, err = s.repo.PurgeStalePending(ctx, cutoff); err != nil {
		return res, fmt.Errorf("purge stale pending: %w", err)
	}
	if res.StatusMessages, err = s.status.PurgeClosed(ctx, cutoff); err != nil {
		return res, fmt.Errorf("purge closed status messages: %w", err)
	}
	return res, nil
}

// ChooseCategoryGroup saves every pending document of the album that anyDocID
// belongs to under cat. The album lives in the database, so it survives a
// restart. A document without an album is saved alone. It returns Already when
// this call saves nothing and finds an already-saved document, or ErrNotFound
// when cleanup removes every target.
func (s *Service) ChooseCategoryGroup(ctx context.Context, user UserID, anyDocID DocumentID, cat Category) (SavedGroup, error) {
	if !cat.Valid() {
		return SavedGroup{}, ErrUnknownCategory
	}
	anchor, err := s.repo.DocumentByID(ctx, user, anyDocID)
	if err != nil {
		return SavedGroup{}, fmt.Errorf("load document: %w", err)
	}
	ids := []DocumentID{anchor.ID}
	pending, err := s.PendingAlbum(ctx, user, anchor.MediaGroupID)
	if err != nil {
		return SavedGroup{}, err
	}
	if len(pending) > 0 {
		ids = ids[:0]
		for _, d := range pending {
			ids = append(ids, d.ID)
		}
	}
	var out SavedGroup
	var alreadySaved bool
	for _, id := range ids {
		saved, err := s.ChooseCategory(ctx, user, id, cat)
		if anchor.MediaGroupID != "" && errors.Is(err, ErrNotFound) {
			// Cleanup may remove a pending member after the album was listed.
			continue
		}
		if err != nil {
			return out, err
		}
		if saved.Already {
			alreadySaved = true
			continue
		}
		out.Docs = append(out.Docs, saved.Doc)
		out.OfferDrive = out.OfferDrive || saved.OfferDrive
		out.First = out.First || saved.First
	}
	out.Already = len(out.Docs) == 0
	if out.Already && !alreadySaved {
		return SavedGroup{}, ErrNotFound
	}
	return out, nil
}

// ChooseCategory saves a pending document under cat. It is idempotent: a second
// tap on an already-saved document returns it flagged Already and changes
// nothing. The category, the automatic title of an untitled document and, when
// cloud storage is connected, the upload job are written in one transaction
// (Uploads.SaveChosen), so a failure leaves the document pending for the next
// tap. Without cloud storage the document stays in Telegram and we may offer to
// connect it.
func (s *Service) ChooseCategory(ctx context.Context, user UserID, id DocumentID, cat Category) (Saved, error) {
	if !cat.Valid() {
		return Saved{}, ErrUnknownCategory
	}
	doc, err := s.repo.DocumentByID(ctx, user, id)
	if err != nil {
		return Saved{}, fmt.Errorf("load document: %w", err)
	}
	if doc.Status == StatusSaved {
		return Saved{Doc: doc, Already: true}, nil
	}

	choice := SaveChoice{User: user, ID: id, Category: cat, Backup: BackupNone}
	if strings.TrimSpace(doc.Title) == "" {
		choice.TitleBase = s.autoTitleBase(cat)
	}
	b, _, err := s.binding(ctx, user)
	if err != nil {
		return Saved{}, err
	}
	connected := b.Cloud() != ""
	if connected {
		choice.Backup = BackupPending
		if doc.FileSize > MaxDriveBytes {
			// Known to be above the limit: skip the doomed download, keep it in Telegram.
			choice.Backup = BackupTooLarge
		}
	}

	title, won, err := s.uploads.SaveChosen(ctx, choice)
	if err != nil {
		return Saved{}, fmt.Errorf("save document: %w", err)
	}
	if !won {
		// Lost a race: a parallel tap saved it, or the purge job deleted it.
		cur, err := s.repo.DocumentByID(ctx, user, id)
		if err != nil {
			return Saved{}, fmt.Errorf("reload document: %w", err)
		}
		return Saved{Doc: cur, Already: true}, nil
	}
	// Here, not in the callers: every path that saves a document (a button, an
	// album, a derived copy) passes this point once, a repeated tap does not.
	s.track(ctx, Event{User: user, Name: EventDocSaved, Props: EventProps{Category: cat, Kind: doc.Kind}})
	doc.Category = cat
	doc.Status = StatusSaved
	if title != "" {
		doc.Title = title
	}
	if connected {
		doc.BackupStatus = choice.Backup
	}
	// The document is committed: a failed count only drops the hint and the Drive
	// nudge, it must not turn a saved document into an error.
	count, err := s.repo.CountSaved(ctx, user)
	if err != nil {
		s.log.WarnContext(ctx, "count saved documents", "err", err, "user_id", user)
		return Saved{Doc: doc}, nil
	}
	return Saved{Doc: doc, OfferDrive: !connected && (count == 1 || count == 5), First: count == 1}, nil
}

// autoTitleBase is "<category> — dd.mm.yyyy" in the service's time zone; the
// save makes it unique in the category (PickAutoTitle) under the owner's lock.
func (s *Service) autoTitleBase(cat Category) string {
	return cat.Label() + " — " + s.now().In(s.loc).Format("02.01.2006")
}

// ReplaceContent swaps the file of a document for in (a converted copy of it),
// keeping id, title and category. A document still waiting for its category is
// swapped too: it stays pending. The user's other document with the same
// file is AlreadySaved and nothing changes; the same file as the current one is
// Replaced unchanged. A backed-up document is queued for a cloud sync; one that
// is not in the cloud changes in the database only, and its upload takes the new file.
// A document that is uploading or syncing is ReplaceBusy, one whose remote file is
// gone ReplaceMissing, an unknown one ErrNotFound. No screen calls it now.
func (s *Service) ReplaceContent(ctx context.Context, user UserID, id DocumentID, in IncomingFile) (Reply, error) {
	in.UserID = user
	cur, err := s.repo.DocumentByID(ctx, user, id)
	if err != nil {
		return nil, fmt.Errorf("load document: %w", err)
	}
	if cur.TgFileUniqueID == in.FileUniqueID {
		return Replaced{Doc: cur}, nil
	}
	if other, err := s.repo.DocumentByFileUniqueID(ctx, user, in.FileUniqueID); err == nil {
		if other.ID == id {
			return Replaced{Doc: other}, nil // a parallel tap already swapped it
		}
		return AlreadySaved{Doc: other}, nil
	} else if !errors.Is(err, ErrNotFound) {
		return nil, fmt.Errorf("lookup document: %w", err)
	}

	// Outside the active cloud or its account only the row changes, like a
	// rename: the remote file stays old.
	b, _, err := s.binding(ctx, user)
	if err != nil {
		return nil, err
	}
	replaced, err := s.syncs.ReplaceContent(ctx, user, id, in, b)
	if errors.Is(err, ErrDuplicateFile) {
		// Lost a race with a save of the same file.
		other, lerr := s.repo.DocumentByFileUniqueID(ctx, user, in.FileUniqueID)
		if lerr != nil {
			return nil, fmt.Errorf("lookup duplicate: %w", lerr)
		}
		return AlreadySaved{Doc: other}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("replace content: %w", err)
	}
	if !replaced {
		return s.replaceRefused(ctx, user, id)
	}
	doc, err := s.repo.DocumentByID(ctx, user, id)
	if err != nil {
		return nil, fmt.Errorf("reload document: %w", err)
	}
	return Replaced{Doc: doc}, nil
}

// replaceRefused explains why the guarded update touched no row.
func (s *Service) replaceRefused(ctx context.Context, user UserID, id DocumentID) (Reply, error) {
	doc, err := s.repo.DocumentByID(ctx, user, id)
	if err != nil {
		return nil, fmt.Errorf("reload document: %w", err)
	}
	if doc.SyncStatus == SyncMissing {
		return ReplaceMissing{Provider: doc.BackupProvider}, nil
	}
	// Uploading, or a sync in flight; if the state changed back between the two
	// statements, a retry by the user will succeed.
	return ReplaceBusy{}, nil
}
