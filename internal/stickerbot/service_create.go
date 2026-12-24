package stickerbot

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
)

// settleTimeout bounds each step that settles an attempt once Telegram may
// have acted: reading a set back after a call lost its answer, storing the
// pack of a set that exists, and looking it up and deleting the set when the
// store fails. They run detached from the request, which may have expired by
// then, so an attempt never leaves Telegram in a state nobody checked.
const settleTimeout = 10 * time.Second

// settleCtx is a context for settling calls: it keeps ctx's values, not its
// cancellation, and ends after settleTimeout.
func settleCtx(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), settleTimeout)
}

// setName makes a fresh set name: a letter for the kind, random hex and the
// required _by_<bot> suffix. Random, so a name says nothing about the user.
func (s *Service) setName(kind Kind, continued bool) string {
	var raw [6]byte
	_, _ = rand.Read(raw[:]) // never fails on supported platforms
	prefix := "s"
	if kind == KindMosaic {
		prefix = "e"
	} else if continued {
		prefix = "sc"
	}
	return prefix + hex.EncodeToString(raw[:]) + "_by_" + s.bot
}

// continuedPack recognizes the longer random name prefix reserved for
// generated counters. Legacy names have one prefix letter and 12 hex digits.
func (s *Service) continuedPack(p Pack) bool {
	name, ok := strings.CutSuffix(p.Name, "_by_"+s.bot)
	return ok && p.Kind == KindStickers && len(name) == 14 && strings.HasPrefix(name, "sc")
}

// generatedCounter reports whether the bot gave cur the number its title ends
// with. The name prefix alone does not prove it, since the user may have
// renamed the pack: another pack of theirs, a deleted one too, must have the
// title that cur's continues.
func (s *Service) generatedCounter(ctx context.Context, u User, cur Pack) (bool, error) {
	if !s.continuedPack(cur) {
		return false, nil
	}
	titles, err := s.repo.OtherStickerTitles(ctx, u.ID, cur.ID)
	if err != nil {
		return false, fmt.Errorf("titles of other packs: %w", err)
	}
	return slices.ContainsFunc(titles, func(prev string) bool { return s.continues(cur.Title, prev) }), nil
}

// continues reports whether the bot would have named the pack after prev
// title. Both plans are tried, since each cuts a long title its own way, and
// the @bot suffix is ignored: a rename may have added or dropped it.
func (s *Service) continues(title, prev string) bool {
	for _, counted := range []bool{true, false} {
		next := nextTitle(s.ShortTitle(prev), counted)
		for _, pro := range []bool{true, false} {
			if s.ShortTitle(s.packTitle(next, pro)) == s.ShortTitle(title) {
				return true
			}
		}
	}
	return false
}

// createAttempts bounds the retries on a taken name; with 48 random bits a
// second collision means something else is wrong.
const createAttempts = 3

// createPack creates the Telegram set of a sticker pack and stores the pack. np
// gives the pack's user and the pack it replaces; its name, kind, title and
// count come from set.
func (s *Service) createPack(ctx context.Context, set NewSet, np NewPack, continued bool) (Pack, error) {
	var err error
	if set.Name, err = s.createSet(ctx, set, continued); err != nil {
		return Pack{}, err
	}
	return s.storePack(ctx, set, np)
}

// storePack stores the pack of a set that exists in Telegram, on a settling
// context: the request may expire, the set must not be left behind for it.
func (s *Service) storePack(ctx context.Context, set NewSet, np NewPack) (Pack, error) {
	np.Name, np.Kind, np.Title, np.Count = set.Name, set.Kind, set.Title, len(set.Stickers)
	sctx, cancel := settleCtx(ctx)
	defer cancel()
	p, err := s.repo.CreatePack(sctx, np)
	if err != nil {
		return s.settleStore(ctx, np, err)
	}
	return p, nil
}

// settleStore settles a pack whose store failed, the set existing in
// Telegram. The store may have committed and lost its answer, so the pack is
// looked up first: found, it is the result. A mosaic whose attempt is still
// recorded is left to RecoverMosaic with ErrMosaicPending: the store may yet
// commit, and what the mosaic took is not lost either way. If it had committed
// and only the lookup failed, RecoverMosaic has nothing to do and the user gets
// no message: the mosaic is among their packs. Otherwise a pack not found means
// the set is deleted; a set that cannot be deleted is reported with
// ErrOrphanSet. If the lookup fails too, the set is kept and reported with
// ErrSetUnconfirmed.
func (s *Service) settleStore(ctx context.Context, np NewPack, storeErr error) (Pack, error) {
	ctx, cancel := settleCtx(ctx) // a fresh budget: the store may have used up its own
	defer cancel()
	p, err := s.repo.PackByName(ctx, np.User, np.Name)
	switch {
	case err == nil:
		s.log.WarnContext(ctx, "pack stored despite an error", "set", np.Name, "err", storeErr)
		return p, nil
	case np.Use != "" && !errors.Is(storeErr, ErrUseGone):
		return Pack{}, fmt.Errorf("store pack of set %s: %w: %w; look up: %w", np.Name, ErrMosaicPending, storeErr, err)
	case !errors.Is(err, ErrNotFound):
		return Pack{}, fmt.Errorf("store pack of set %s: %w: %w; look up: %w", np.Name, ErrSetUnconfirmed, storeErr, err)
	}
	if dropErr := s.dropSet(ctx, np.Name); dropErr != nil {
		// The cleanup error is kept as text: what the user is told depends on
		// the lost pack, not on why the cleanup failed (its 429 is not theirs).
		return Pack{}, fmt.Errorf("store pack: %w; set %s: %w: %v", storeErr, np.Name, ErrOrphanSet, dropErr) //nolint:errorlint // see above
	}
	return Pack{}, fmt.Errorf("store pack: %w", storeErr)
}

// createSet creates a Telegram set and returns its name, taking another one
// when Telegram says the name is taken.
func (s *Service) createSet(ctx context.Context, set NewSet, continued bool) (string, error) {
	var err error
	for range createAttempts {
		set.Name = s.setName(set.Kind, continued)
		if err = s.createOnce(ctx, set); !errors.Is(err, ErrNameTaken) {
			break
		}
	}
	return set.Name, err
}

// createMosaic reserves what the mosaic takes, creates its set and stores the
// pack. The attempt is recorded under the set's name before Telegram is asked,
// so whatever happens after leads to one of three ends: the pack is stored and
// the attempt committed with it; there is no set and the attempt is released;
// ErrMosaicPending leaves both to RecoverMosaic.
func (s *Service) createMosaic(ctx context.Context, set NewSet, use NewUse) (Pack, error) {
	var err error
	for range createAttempts {
		set.Name = s.setName(set.Kind, false)
		use.ID, use.Set, use.At = UseID(uuid.NewString()), set.Name, s.now()
		if err = s.reserve(ctx, use); err != nil {
			return Pack{}, err
		}
		err = s.createOnce(ctx, set)
		switch {
		case err == nil:
			return s.storePack(ctx, set, NewPack{User: use.User, Grid: use.Grid, Use: use.ID})
		case errors.Is(err, ErrSetUnconfirmed):
			return Pack{}, fmt.Errorf("%w: %w", ErrMosaicPending, err)
		}
		s.release(ctx, use.ID)
		if !errors.Is(err, ErrNameTaken) {
			break
		}
	}
	return Pack{}, err
}

// reserve records an attempt. After a failure other than a refusal the record
// may exist with its answer lost, so it is released.
func (s *Service) reserve(ctx context.Context, use NewUse) error {
	err := s.repo.ReserveUse(ctx, use)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, ErrNotFound): // the user deleted their data meanwhile
		return fmt.Errorf("reserve mosaic: %w: %w", ErrUseGone, err)
	case !errors.Is(err, ErrMosaicLimit) && !errors.Is(err, ErrTermsChanged):
		s.release(ctx, use.ID)
	}
	return fmt.Errorf("reserve mosaic: %w", err)
}

// release gives back what an attempt without a set took. A failure is only
// logged: RecoverMosaic finds no set and releases it.
func (s *Service) release(ctx context.Context, id UseID) {
	ctx, cancel := settleCtx(ctx)
	defer cancel()
	if _, err := s.repo.ReleaseUse(ctx, id); err != nil {
		s.log.WarnContext(ctx, "release mosaic attempt", "use_id", id, "err", err)
	}
}

// createOnce asks Telegram once for the set under its name, so a set whose
// creation lost its answer is found by that name. ErrSetUnconfirmed if it may
// exist; after any other error it does not.
func (s *Service) createOnce(ctx context.Context, set NewSet) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("create sticker set: %w", err) // nothing sent yet
	}
	err := s.sets.Create(ctx, set)
	switch {
	case err == nil:
		return nil
	case definitive(err):
		return fmt.Errorf("create sticker set: %w", err)
	}
	return s.settleCreate(ctx, set, err)
}

// settleCreate reads back a set whose creation got no clear answer. Only a
// set with the asked title, kind and number of stickers counts: it is the one
// created and is adopted. Anything else is ErrSetUnconfirmed, a missing set
// included, since the request may still land in Telegram; the set is neither
// adopted nor deleted.
func (s *Service) settleCreate(ctx context.Context, set NewSet, createErr error) error {
	ctx, cancel := settleCtx(ctx)
	defer cancel()
	got, err := s.sets.Get(ctx, set.Name)
	switch {
	case err != nil:
		return fmt.Errorf("create sticker set %s: %w: %w; read back: %w", set.Name, ErrSetUnconfirmed, createErr, err)
	case got.Title != set.Title || got.Kind != set.Kind || len(got.Stickers) != len(set.Stickers):
		return fmt.Errorf("create sticker set %s: %w: %w; read back another set", set.Name, ErrSetUnconfirmed, createErr)
	}
	s.log.WarnContext(ctx, "sticker set created despite an error", "set", set.Name, "err", createErr)
	return nil
}

// dropSet deletes a set the database did not store; ctx is a settling one.
func (s *Service) dropSet(ctx context.Context, name string) error {
	if err := s.sets.DeleteSet(ctx, name); err != nil && !errors.Is(err, ErrSetGone) {
		return fmt.Errorf("delete sticker set: %w", err)
	}
	return nil
}
