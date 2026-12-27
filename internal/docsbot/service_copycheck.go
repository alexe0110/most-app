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
// the check learned and whether a provider failure ends the page.
// Recent marks a verdict of a lookup less than remoteCheckEvery ago, reported
// again instead of asking the cloud.
type copyCheck struct {
	card    Card
	outcome checkOutcome
	stop    CopyCheckStop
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
func (s *Service) CheckCopies(ctx context.Context, user UserID, after CopyCursor) (CopyCheck, error) {
	b, storage, err := s.binding(ctx, user)
	if err != nil {
		return CopyCheck{}, err
	}
	res := CopyCheck{Provider: b.Cloud(), Next: after, CheckedAt: s.now().In(s.loc)}
	if b.Cloud() == "" {
		res.Stop = CopyCheckNotConnected
		return res, nil
	}
	target := CloudTarget{Provider: b.Provider, Generation: b.Generation}
	if !after.IsZero() && after.Target != target {
		res.Stop = CopyCheckChanged
		return res, nil
	}
	res.Next.Target = target
	ctx, cancel := context.WithTimeout(ctx, CopyCheckBudget)
	defer cancel()
	q := CopyQuery{Provider: b.Provider, Account: b.Account, After: after.ExportCursor, Limit: copyCheckPage}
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
			res.Stop = checked.stop
		}
		if res.Stop == CopyCheckUnavailable {
			break
		}
		res.Next.ExportCursor = ExportCursor{CreatedAt: listed.CreatedAt, ID: listed.ID}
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
// of them ends the page: the bot backs off from the provider.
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
// once a minute per remote file and binding. A provider failure is counted
// as unknown, while a repository failure is returned to the caller.
func (s *Service) checkCopy(ctx context.Context, user UserID, card Card, b Binding, storage Storage) (copyCheck, error) {
	doc := card.Doc
	switch {
	case doc.RemoteID == "" || !settledCopy(b, doc):
		return copyCheck{card: card, outcome: checkSkipped}, nil
	case !b.Acts(doc) && card.OtherAccount:
		// A file outside the active account is not ours to check.
		return copyCheck{card: card, outcome: checkOtherAccount}, nil
	case !checkable(b, doc):
		return copyCheck{card: card, outcome: checkSkipped}, nil
	}
	// Only a real lookup takes a throttle slot; every exit above is no lookup.
	key := remoteCheckKey{id: doc.ID, remoteID: doc.RemoteID, binding: b}
	if last, allowed := s.allowRemoteCheck(key); !allowed {
		return copyCheck{card: card, outcome: last.verdict, stop: last.stop, recent: last.verdict != checkUnknown}, nil
	}
	ctx = WithBinding(ctx, b)
	var (
		checked copyCheck
		err     error
	)
	if needsProof(b, doc) || doc.SyncStatus == SyncFailed {
		checked, err = s.checkOwner(ctx, user, card, b, storage)
	} else {
		checked, err = s.checkExists(ctx, user, card, b, storage)
	}
	s.finishRemoteCheck(key, checked, err == nil && ctx.Err() == nil)
	return checked, err
}

// settledCopy reports a backed-up document whose copy a lookup can say something
// about: its last write has a known outcome and nothing is on its way there. A
// failed update of a Google copy counts when knowing the owner may mend it.
func settledCopy(b Binding, doc Document) bool {
	if !doc.InDrive() || doc.SyncReason == SyncReasonUncertain || doc.SyncReason == SyncReasonInFlight {
		return false
	}
	recoverable := doc.BackupProvider == ProviderGoogle && doc.SyncStatus == SyncFailed &&
		(needsProof(b, doc) || doc.SyncReason == SyncReasonManual)
	return doc.SyncStatus == SyncOK || doc.SyncStatus == SyncMissing || recoverable
}

// checkable reports that the copy check asks the cloud about doc's copy, and does
// not just count it as skipped: the copy is the connection's own or, on Google
// Drive, may prove to be.
func checkable(b Binding, doc Document) bool {
	return settledCopy(b, doc) && b.Acts(doc) && (b.Provider != ProviderYandex || b.Copy(doc) == CopyOwn)
}

// checkExists is checkCopy's lookup of a copy of the connection's own: an
// uncertain identity goes to manual recovery, distinct from missing; a present
// file whose new content is not synced yet keeps its status.
func (s *Service) checkExists(ctx context.Context, user UserID, card Card, b Binding, storage Storage) (copyCheck, error) {
	checkCtx, cancel := context.WithTimeout(ctx, remoteCheckTimeout)
	defer cancel()
	file := remotePlacement(card.Doc)
	exists, err := storage.FileExists(checkCtx, user, file)
	// Yandex Disk knows a file by its path and the bot does not rename files there, so a
	// copy may still be under an earlier form of its name.
	former := formerRemoteName(card.Doc)
	if errors.Is(err, ErrStorageManual) && b.Provider == ProviderYandex && former != file.Name {
		file.Name = former
		exists, err = storage.FileExists(checkCtx, user, file)
	}
	switch {
	case errors.Is(err, ErrStorageManual):
		return s.applyVerdict(ctx, user, card, b, checkUnknown)
	case err != nil:
		return copyCheck{card: card, outcome: checkUnknown, stop: stopFor(err)}, nil
	case exists:
		return s.applyVerdict(ctx, user, card, b, checkPresent)
	default:
		return s.applyVerdict(ctx, user, card, b, checkMissing)
	}
}

// checkOwner is checkCopy's check of an unverified Google copy: its owner,
// within remoteCheckTimeout. The owner's account is recorded on the copy;
// a missing file alone cannot prove ownership.
func (s *Service) checkOwner(ctx context.Context, user UserID, card Card, b Binding, storage Storage) (copyCheck, error) {
	checkCtx, cancel := context.WithTimeout(ctx, remoteCheckTimeout)
	defer cancel()
	own, err := s.proveCopy(checkCtx, user, b, storage, card.Doc)
	var lookup *ownerLookupError
	switch {
	case errors.As(err, &lookup), errors.Is(err, ErrBindingChanged), errors.Is(err, ErrAccountUnknown):
		return copyCheck{card: card, outcome: checkUnknown, stop: stopFor(err)}, nil
	case err != nil:
		return copyCheck{card: card}, err
	case !own:
		card.Unverified = false
		card.OtherAccount = true
		return copyCheck{card: card, outcome: checkOtherAccount}, nil
	}
	card.Unverified = false
	return s.applyVerdict(ctx, user, card, b, checkPresent)
}

// applyVerdict updates only the exact copy and status that were checked.
// A concurrent edit that wins the conditional write invalidates the verdict.
func (s *Service) applyVerdict(ctx context.Context, user UserID, card Card, b Binding, verdict checkOutcome) (copyCheck, error) {
	result := copyCheck{card: card, outcome: verdict}
	doc := card.Doc
	var to SyncStatus
	var reason string
	switch {
	case verdict == checkUnknown: // FileExists reported uncertain identity.
		to, reason = SyncFailed, SyncReasonManual
	case verdict == checkMissing && doc.SyncStatus == SyncOK:
		to = SyncMissing
	case verdict == checkPresent && doc.SyncStatus == SyncMissing && !doc.ContentDirty:
		to = SyncOK
	case verdict == checkPresent && doc.SyncStatus == SyncFailed && doc.SyncReason == SyncReasonManual:
		// Ownership is now verified. Keep dirty content for an explicit retry.
		to = SyncFailed
	default:
		return result, nil
	}
	moved, err := s.transitionSync(ctx, user, b, doc, to, reason)
	if errors.Is(err, ErrBindingChanged) {
		return copyCheck{card: card, outcome: checkUnknown, stop: CopyCheckChanged}, nil
	}
	if err != nil || !moved {
		return copyCheck{card: card, outcome: checkSkipped}, err
	}
	result.card.Doc.SyncStatus, result.card.Doc.SyncReason = to, reason
	return result, nil
}

// A replacement upload can change the file without changing the binding.
type remoteCheckKey struct {
	id       DocumentID
	remoteID string
	binding  Binding
}

type remoteCheck struct {
	at      time.Time
	verdict checkOutcome
	stop    CopyCheckStop
}

// allowRemoteCheck reserves a lookup or returns the previous result. While
// the lookup is running, back off as for an unanswered request. A full map
// skips just this copy; it says nothing about the provider's availability.
func (s *Service) allowRemoteCheck(key remoteCheckKey) (remoteCheck, bool) {
	now := s.now()
	s.checksMu.Lock()
	defer s.checksMu.Unlock()
	for k, c := range s.checks {
		if now.Sub(c.at) >= remoteCheckEvery {
			delete(s.checks, k)
		}
	}
	if c, recent := s.checks[key]; recent {
		return c, false
	}
	if len(s.checks) >= MaxDocumentsPerUser {
		return remoteCheck{verdict: checkUnknown}, false
	}
	s.checks[key] = remoteCheck{at: now, verdict: checkUnknown, stop: CopyCheckUnavailable}
	return remoteCheck{}, true
}

// A stopped check or a failed local write must be retried immediately. A
// provider timeout, unlike caller cancellation, stays throttled.
func (s *Service) finishRemoteCheck(key remoteCheckKey, result copyCheck, keep bool) {
	s.checksMu.Lock()
	defer s.checksMu.Unlock()
	if !keep || result.outcome == checkSkipped || result.stop == CopyCheckChanged {
		delete(s.checks, key)
	} else if c, ok := s.checks[key]; ok {
		c.verdict, c.stop = result.outcome, result.stop
		s.checks[key] = c
	}
}
