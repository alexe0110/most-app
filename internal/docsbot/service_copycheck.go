package docsbot

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// checkOutcome is what one check learned about a document's cloud copy.
type checkOutcome int

const (
	// checkSkipped: the copy is not checked (see CopyCheck.Skipped).
	checkSkipped checkOutcome = iota
	// checkPresent: the cloud confirmed the file.
	checkPresent
	// checkMissing: the cloud definitively said the file is not there.
	checkMissing
	// checkUnknown: no definite answer (timeout, network, throttling, unclear
	// identity, a throttled copy whose last lookup gave none); never a missing
	// file.
	checkUnknown
	// checkOtherAccount: the copy is another account's; the connection cannot see it.
	checkOtherAccount
)

// copyCheck is the result of checkCopy: the card as the check left it, what
// the check learned and, for checkUnknown, the storage failure behind it.
// Recent marks a verdict of a lookup less than remoteCheckEvery ago, reported
// again instead of asking the cloud.
type copyCheck struct {
	card    Card
	outcome checkOutcome
	cause   error
	recent  bool
}

// CheckCopies is the explicit check the user asks for: it goes through up to
// copyCheckPage copies recorded in the active cloud after the cursor, oldest
// first, and checks each as OpenCard does (checkCopy), within CopyCheckBudget.
// A deleted document is passed over. A revoked grant, a changed connection or
// a cloud that does not answer ends the page early; so does ctx or the budget
// (CopyCheckInterrupted), with Next before the copy left unchecked; a cloud
// that does not answer (CopyCheckUnavailable) leaves Next before the copy it
// did not answer about, so checking again starts with it. Without an active
// cloud nothing is checked. A database error fails the whole page.
func (s *Service) CheckCopies(ctx context.Context, user UserID, after ExportCursor) (CopyCheck, error) {
	b, storage, err := s.binding(ctx, user)
	if err != nil {
		return CopyCheck{}, err
	}
	res := CopyCheck{Provider: b.Cloud(), Next: after, CheckedAt: s.now().In(s.loc)}
	if b.Cloud() == "" {
		res.Stop = CopyCheckNotConnected
		return res, nil
	}
	ctx, cancel := context.WithTimeout(ctx, CopyCheckBudget)
	defer cancel()
	q := CopyQuery{Provider: b.Provider, Account: b.Account, After: after, Limit: copyCheckPage}
	if res.Total, res.Remaining, err = s.repo.CountCopiesToCheck(ctx, user, q); err != nil {
		return interruptedOr(ctx, res, fmt.Errorf("count copies to check: %w", err))
	}
	docs, err := s.repo.CopiesToCheck(ctx, user, q)
	if err != nil {
		return interruptedOr(ctx, res, fmt.Errorf("list copies to check: %w", err))
	}
	for _, listed := range docs {
		if ctx.Err() != nil {
			res.Stop = CopyCheckInterrupted
			break
		}
		checked, found, err := s.checkListed(ctx, user, b, storage, listed.ID)
		if ctx.Err() != nil {
			// Stopped or out of time mid-check: whatever came back is not an
			// answer about this copy, so continuing starts with it.
			res.Stop = CopyCheckInterrupted
			break
		}
		if err != nil {
			return CopyCheck{}, err
		}
		if found {
			res.add(checked)
			res.Stop = stopFor(checked.cause)
		}
		if res.Stop == CopyCheckUnavailable {
			break
		}
		res.Next = ExportCursor{CreatedAt: listed.CreatedAt, ID: listed.ID}
		res.Remaining = max(res.Remaining-1, 0)
		if res.Stop != CopyCheckDone {
			break
		}
	}
	return res, nil
}

// interruptedOr is a failed read of CheckCopies: the page so far when the
// user stopped it or its time ran out, err otherwise.
func interruptedOr(ctx context.Context, res CopyCheck, err error) (CopyCheck, error) {
	if ctx.Err() != nil {
		res.Stop = CopyCheckInterrupted
		return res, nil
	}
	return CopyCheck{}, err
}

// checkListed re-reads a listed document, which may have changed or gone
// since the listing, and checks its copy; found is false when it is gone.
func (s *Service) checkListed(ctx context.Context, user UserID, b Binding, storage Storage, id DocumentID) (copyCheck, bool, error) {
	doc, err := s.repo.DocumentByID(ctx, user, id)
	if errors.Is(err, ErrNotFound) {
		return copyCheck{}, false, nil
	}
	if err != nil {
		return copyCheck{}, false, fmt.Errorf("load document: %w", err)
	}
	checked, err := s.checkCopy(ctx, user, cardOf(b, doc), b, storage)
	return checked, true, err
}

// add counts one checked copy; a recently checked one also counts as Recent.
func (c *CopyCheck) add(r copyCheck) {
	if r.recent {
		c.Recent++
	}
	switch r.outcome {
	case checkPresent:
		c.Present++
	case checkMissing:
		c.Missing++
		c.MissingDocs = append(c.MissingDocs, r.card.Doc)
	case checkUnknown:
		c.Unknown++
	case checkOtherAccount:
		c.OtherAccount++
	default:
		c.Skipped++
	}
}

// stopFor is whether a copy's failed check ends the page. A missing file,
// unclear identity or an unknown account are answers about that copy alone.
// The adapters do not tell throttling from other transient failures, so any
// of them ends the page: the bot backs off from the provider. So does
// errLookupUnanswered: the provider has not answered within the minute.
func stopFor(cause error) CopyCheckStop {
	switch {
	case cause == nil, errors.Is(cause, ErrStorageManual), errors.Is(cause, ErrAccountUnknown), errors.Is(cause, ErrRemoteMissing):
		return CopyCheckDone
	case errors.Is(cause, ErrStorageRevoked):
		return CopyCheckRevoked
	case errors.Is(cause, ErrBindingChanged), errors.Is(cause, ErrStorageDisconnected):
		return CopyCheckChanged
	default:
		return CopyCheckUnavailable
	}
}

// checkCopy checks a card's remote file for OpenCard and CheckCopies: at most
// once a minute per document and binding, within remoteCheckTimeout, it asks
// the cloud whether the file still exists and flips the sync status ok <->
// missing accordingly. An unverified Google copy is checked by its owner
// instead, which also records whose it is. A copy in another account is not
// checked: the connection cannot see it; neither is a Yandex copy of an
// unknown account. A failed check changes nothing and is checkUnknown with its
// cause; only a database error is returned. Within the minute the verdict of
// the last lookup is reported again (recent); without one, the copy is
// checkUnknown and the cloud is not asked: errLookupUnanswered when that
// lookup got no answer, no cause when the throttle has no room to track it.
func (s *Service) checkCopy(ctx context.Context, user UserID, card Card, b Binding, storage Storage) (copyCheck, error) {
	doc := card.Doc
	skipped := copyCheck{card: card, outcome: checkSkipped}
	if doc.SyncReason == SyncReasonUncertain || doc.SyncReason == SyncReasonInFlight {
		return skipped, nil
	}
	recoverable := doc.BackupProvider == ProviderGoogle && doc.SyncStatus == SyncFailed &&
		(needsProof(b, doc) || doc.SyncReason == SyncReasonManual)
	if !doc.InDrive() || doc.RemoteID == "" || (doc.SyncStatus != SyncOK && doc.SyncStatus != SyncMissing && !recoverable) {
		return skipped, nil
	}
	if !b.Acts(doc) {
		// A file outside the active cloud or its account is not ours to check.
		if card.OtherAccount {
			return copyCheck{card: card, outcome: checkOtherAccount}, nil
		}
		return skipped, nil
	}
	if b.Provider == ProviderYandex && b.Copy(doc) != CopyOwn {
		return skipped, nil
	}
	// Only a real lookup takes a throttle slot; every exit above is no lookup.
	if allowed, last, cause := s.allowRemoteCheck(doc.ID, b); !allowed {
		return copyCheck{card: card, outcome: last, cause: cause, recent: last != checkUnknown}, nil
	}
	ctx = WithBinding(ctx, b)
	var (
		checked copyCheck
		err     error
	)
	if needsProof(b, doc) || recoverable {
		checked, err = s.checkOwner(ctx, user, card, b, storage)
	} else {
		checked, err = s.checkExists(ctx, user, card, b, storage)
	}
	s.answered(doc.ID, b, checked.outcome)
	return checked, err
}

// checkExists is checkCopy's lookup of a copy of the connection's own: an
// uncertain identity goes to manual recovery, distinct from missing; a present
// file whose new content is not synced yet keeps its status.
func (s *Service) checkExists(ctx context.Context, user UserID, card Card, b Binding, storage Storage) (copyCheck, error) {
	checkCtx, cancel := context.WithTimeout(ctx, remoteCheckTimeout)
	defer cancel()
	exists, err := storage.FileExists(checkCtx, user, remotePlacement(card.Doc))
	switch {
	case errors.Is(err, ErrStorageManual):
		card, err := s.moveCardSync(ctx, user, card, b, SyncFailed, SyncReasonManual)
		return copyCheck{card: card, outcome: checkUnknown, cause: ErrStorageManual}, err
	case err != nil:
		s.unanswered(ctx, card.Doc.ID, b)
		return copyCheck{card: card, outcome: checkUnknown, cause: err}, nil
	case exists && card.Doc.ContentDirty:
		return copyCheck{card: card, outcome: checkPresent}, nil
	case exists:
		card, err := s.moveCardSync(ctx, user, card, b, SyncOK, "")
		return copyCheck{card: card, outcome: checkPresent}, err
	}
	card, err = s.moveCardSync(ctx, user, card, b, SyncMissing, "")
	return copyCheck{card: card, outcome: checkMissing}, err
}

// checkOwner is checkCopy's check of an unverified Google copy: its owner,
// within remoteCheckTimeout. The owner's account is recorded on the copy;
// another account's copy is shown as such, never as missing. A gone file is
// missing as with FileExists.
func (s *Service) checkOwner(ctx context.Context, user UserID, card Card, b Binding, storage Storage) (copyCheck, error) {
	checkCtx, cancel := context.WithTimeout(ctx, remoteCheckTimeout)
	defer cancel()
	own, err := s.proveCopy(checkCtx, user, b, storage, card.Doc)
	switch {
	case errors.Is(err, ErrRemoteMissing):
		card, err := s.moveCardSync(ctx, user, card, b, SyncMissing, "")
		return copyCheck{card: card, outcome: checkMissing}, err
	case err != nil:
		s.unanswered(ctx, card.Doc.ID, b)
		return copyCheck{card: card, outcome: checkUnknown, cause: err}, nil
	case !own:
		card.Unverified = false
		card.OtherAccount = true
		return copyCheck{card: card, outcome: checkOtherAccount}, nil
	}
	card.Unverified = false
	if card.Doc.SyncStatus == SyncFailed && card.Doc.SyncReason == SyncReasonManual {
		// The owner has now been verified. Keep the dirty content and let the
		// user explicitly retry the failed sync.
		moved, err := s.transitionSync(ctx, user, b, card.Doc, SyncFailed, "")
		if errors.Is(err, ErrBindingChanged) {
			return copyCheck{card: card, outcome: checkPresent}, nil
		}
		if err != nil {
			return copyCheck{card: card, outcome: checkPresent}, err
		}
		if moved {
			card.Doc.SyncReason = ""
		}
		return copyCheck{card: card, outcome: checkPresent}, nil
	}
	card, err = s.moveCardSync(ctx, user, card, b, SyncOK, "")
	return copyCheck{card: card, outcome: checkPresent}, err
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

// remoteCheckKey is one document's remote check under one binding.
type remoteCheckKey struct {
	id      DocumentID
	binding Binding
}

// remoteCheck is the last lookup of a remote file: when it started and its
// definite verdict (checkPresent, checkMissing or checkOtherAccount), or
// checkUnknown while it has none: still running, timed out or failed.
type remoteCheck struct {
	at      time.Time
	verdict checkOutcome
}

// errLookupUnanswered is the cause of a throttled copy whose lookup within
// remoteCheckEvery got no answer (timeout, network, throttling).
var errLookupUnanswered = errors.New("last lookup within the minute got no answer")

// allowRemoteCheck reports whether the document's remote file may be looked up
// now and, if so, records the attempt. If not, last is the verdict of the
// lookup within the window; checkUnknown with errLookupUnanswered when it got
// none, and checkUnknown with no cause when the map is full. Entries older
// than the throttle window are dropped on the way, and the map holds at most
// MaxDocumentsPerUser entries.
func (s *Service) allowRemoteCheck(id DocumentID, b Binding) (allowed bool, last checkOutcome, cause error) {
	key := remoteCheckKey{id: id, binding: b}
	now := s.now()
	s.checksMu.Lock()
	defer s.checksMu.Unlock()
	for k, c := range s.checks {
		if now.Sub(c.at) >= remoteCheckEvery {
			delete(s.checks, k)
		}
	}
	if c, recent := s.checks[key]; recent {
		if c.verdict == checkUnknown {
			return false, checkUnknown, errLookupUnanswered
		}
		return false, c.verdict, nil
	}
	if len(s.checks) >= MaxDocumentsPerUser {
		return false, checkUnknown, nil
	}
	s.checks[key] = remoteCheck{at: now, verdict: checkUnknown}
	return true, checkUnknown, nil
}

// answered records a lookup's verdict on its throttle entry when it is a
// definite one; an entry dropped meanwhile (unanswered, window over) stays gone.
func (s *Service) answered(id DocumentID, b Binding, outcome checkOutcome) {
	if outcome != checkPresent && outcome != checkMissing && outcome != checkOtherAccount {
		return
	}
	key := remoteCheckKey{id: id, binding: b}
	s.checksMu.Lock()
	defer s.checksMu.Unlock()
	if c, ok := s.checks[key]; ok {
		c.verdict = outcome
		s.checks[key] = c
	}
}

// unanswered forgets the throttle entry of a lookup the caller stopped (user
// stop or the CopyCheckBudget) before the cloud answered, so the next check
// looks the copy up at once instead of reporting it as unknown.
// ctx is the caller's, not the per-call one: a cloud slower than
// remoteCheckTimeout is a non-answer of the cloud and stays throttled.
func (s *Service) unanswered(ctx context.Context, id DocumentID, b Binding) {
	if ctx.Err() == nil {
		return
	}
	s.checksMu.Lock()
	defer s.checksMu.Unlock()
	delete(s.checks, remoteCheckKey{id: id, binding: b})
}
