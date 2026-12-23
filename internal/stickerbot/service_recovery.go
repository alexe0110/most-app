package stickerbot

import (
	"context"
	"errors"
	"fmt"
	"time"
)

const (
	// recoveryAge is when an unsettled attempt is taken for abandoned. A request
	// settles its own within its handler's minutes and a few settleTimeouts, in
	// any process, so past it no one else works on the attempt.
	recoveryAge = 15 * time.Minute
	// RecoveryBatch is how many attempts StaleMosaics lists at once: a shorter
	// list is the last one.
	RecoveryBatch = 50
)

// Recovery is how RecoverMosaic ended.
type Recovery struct {
	// Settled is false if the attempt was settled before: by a request or by
	// another process, which tells the user.
	Settled bool
	Pack    *Pack // nil if there is no set: nothing was spent
}

// StaleMosaics lists the attempts no request settled, oldest first, at most
// RecoveryBatch of those that come after the given one; the zero StaleUse
// begins. Their process died, or Telegram or the database gave no clear answer.
func (s *Service) StaleMosaics(ctx context.Context, after StaleUse) ([]StaleUse, error) {
	uses, err := s.repo.StaleUses(ctx, s.now().Add(-recoveryAge), after, RecoveryBatch)
	if err != nil {
		return nil, fmt.Errorf("stale mosaics: %w", err)
	}
	return uses, nil
}

// RecoverMosaic settles an abandoned attempt by its set in Telegram. An error
// leaves it for the next pass.
func (s *Service) RecoverMosaic(ctx context.Context, use StaleUse) (Recovery, error) {
	unlock, err := s.locks.lock(ctx, use.User.ID)
	if err != nil {
		return Recovery{}, err
	}
	defer unlock()
	set, err := s.sets.Get(ctx, use.Set)
	// The answer of a write must not be lost to a shutdown: the user would never
	// be told.
	sctx, cancel := settleCtx(ctx)
	defer cancel()
	switch {
	case errors.Is(err, ErrSetGone):
		return s.releaseStale(sctx, use.ID)
	case err != nil:
		return Recovery{}, fmt.Errorf("read mosaic set: %w", err)
	case set.Kind != KindMosaic:
		return Recovery{}, fmt.Errorf("read mosaic set: it is of kind %q", set.Kind)
	}
	return s.adoptMosaic(sctx, use, set)
}

// releaseStale releases an abandoned attempt that has no set. The release may
// go through and lose its answer, so it is tried once more. An attempt settled
// by then counts as settled here, though another process may have done it at the
// same moment: a second message does no harm, while no message leaves the user
// waiting for one.
func (s *Service) releaseStale(ctx context.Context, id UseID) (Recovery, error) {
	released, err := s.repo.ReleaseUse(ctx, id)
	if err == nil {
		return Recovery{Settled: released}, nil
	}
	ctx, cancel := settleCtx(ctx) // a fresh budget: the first try may have used up its own
	defer cancel()
	if _, againErr := s.repo.ReleaseUse(ctx, id); againErr != nil {
		return Recovery{}, fmt.Errorf("release mosaic attempt: %w; again: %w", err, againErr)
	}
	return Recovery{Settled: true}, nil
}

// adoptMosaic stores the pack of an abandoned attempt's set. The name is random
// and only the bot makes sets under it, so the set is the attempt's whatever is
// in it now: the user may have changed it since, and the pack is stored as
// Telegram has it. The store may go through and lose its answer, so after an
// error the pack is looked up: no later pass would find the attempt.
func (s *Service) adoptMosaic(ctx context.Context, use StaleUse, set Set) (Recovery, error) {
	p, err := s.repo.CreatePack(ctx, NewPack{
		User: use.User.ID, Kind: set.Kind, Name: use.Set, Title: set.Title, Count: len(set.Stickers),
		Grid: use.Grid, Use: use.ID,
	})
	switch {
	case errors.Is(err, ErrUseGone):
		return Recovery{}, nil
	case err == nil:
		return Recovery{Settled: true, Pack: &p}, nil
	}
	ctx, cancel := settleCtx(ctx) // a fresh budget: the store may have used up its own
	defer cancel()
	p, lookErr := s.repo.PackByName(ctx, use.User.ID, use.Set)
	if lookErr != nil {
		return Recovery{}, fmt.Errorf("store recovered mosaic: %w; look up: %w", err, lookErr)
	}
	s.log.WarnContext(ctx, "recovered mosaic stored despite an error", "set", use.Set, "err", err)
	return Recovery{Settled: true, Pack: &p}, nil
}

// PurgeEvents deletes the product events past EventRetention.
func (s *Service) PurgeEvents(ctx context.Context) error {
	if err := s.repo.DeleteEventsBefore(ctx, s.now().Add(-EventRetention)); err != nil {
		return fmt.Errorf("purge events: %w", err)
	}
	return nil
}
