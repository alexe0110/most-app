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
	// recoveryBatch bounds one pass; the rest waits for the next one.
	recoveryBatch = 50
)

// Recovery is how RecoverMosaic ended.
type Recovery struct {
	// Settled is false if the attempt was settled before: by a request or by
	// another process, which tells the user.
	Settled bool
	Pack    *Pack // nil if there is no set: nothing was spent
}

// StaleMosaics lists the attempts no request settled, oldest first, at most
// recoveryBatch: their process died, or Telegram or the database gave no clear
// answer.
func (s *Service) StaleMosaics(ctx context.Context) ([]StaleUse, error) {
	uses, err := s.repo.StaleUses(ctx, s.now().Add(-recoveryAge), recoveryBatch)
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
		released, err := s.repo.ReleaseUse(sctx, use.ID)
		if err != nil {
			return Recovery{}, fmt.Errorf("release mosaic attempt: %w", err)
		}
		return Recovery{Settled: released}, nil
	case err != nil:
		return Recovery{}, fmt.Errorf("read mosaic set: %w", err)
	case set.Kind != KindMosaic:
		return Recovery{}, fmt.Errorf("read mosaic set: it is of kind %q", set.Kind)
	}
	return s.adoptMosaic(sctx, use, set)
}

// adoptMosaic stores the pack of an abandoned attempt's set. The name is random
// and only the bot makes sets under it, so the set is the attempt's whatever is
// in it now: the user may have changed it since, and the pack is stored as
// Telegram has it.
func (s *Service) adoptMosaic(ctx context.Context, use StaleUse, set Set) (Recovery, error) {
	p, err := s.repo.CreatePack(ctx, NewPack{
		User: use.User.ID, Kind: set.Kind, Name: use.Set, Title: set.Title, Count: len(set.Stickers),
		Grid: use.Grid, Use: use.ID,
	})
	switch {
	case errors.Is(err, ErrUseGone):
		return Recovery{}, nil
	case err != nil:
		return Recovery{}, fmt.Errorf("store recovered mosaic: %w", err)
	}
	return Recovery{Settled: true, Pack: &p}, nil
}

// PurgeEvents deletes the product events past EventRetention.
func (s *Service) PurgeEvents(ctx context.Context) error {
	if err := s.repo.DeleteEventsBefore(ctx, s.now().Add(-EventRetention)); err != nil {
		return fmt.Errorf("purge events: %w", err)
	}
	return nil
}
