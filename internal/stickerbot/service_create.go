package stickerbot

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"time"
)

// settleTimeout bounds the Telegram calls that settle an attempt: reading a
// set back after a call lost its answer and deleting a set the database did
// not store. They run detached from the request, which may have expired by
// then, so an attempt never leaves Telegram in a state nobody checked.
const settleTimeout = 10 * time.Second

// settleCtx is a context for settling calls: it keeps ctx's values, not its
// cancellation, and ends after settleTimeout.
func settleCtx(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), settleTimeout)
}

// setName makes a fresh set name: a letter for the kind, random hex and the
// required _by_<bot> suffix. Random, so a name says nothing about the user.
func (s *Service) setName(kind Kind) string {
	var raw [6]byte
	_, _ = rand.Read(raw[:]) // never fails on supported platforms
	prefix := "s"
	if kind == KindMosaic {
		prefix = "e"
	}
	return prefix + hex.EncodeToString(raw[:]) + "_by_" + s.bot
}

// createAttempts bounds the retries on a taken name; with 48 random bits a
// second collision means something else is wrong.
const createAttempts = 3

// createPack creates the Telegram set and stores its pack. np gives the
// pack's user, grid and the pack it replaces; its name, kind, title and count
// come from set. If the database does not take the pack, the set is deleted;
// a set that cannot be deleted is reported with ErrOrphanSet.
func (s *Service) createPack(ctx context.Context, set NewSet, np NewPack) (Pack, error) {
	name, err := s.createSet(ctx, set)
	if err != nil {
		return Pack{}, err
	}
	np.Name, np.Kind, np.Title, np.Count = name, set.Kind, set.Title, len(set.Stickers)
	p, err := s.repo.CreatePack(ctx, np)
	if err == nil {
		return p, nil
	}
	if dropErr := s.dropSet(ctx, name); dropErr != nil {
		return Pack{}, fmt.Errorf("store pack: %w; set %s: %w: %w", err, name, ErrOrphanSet, dropErr)
	}
	return Pack{}, fmt.Errorf("store pack: %w", err)
}

// createSet creates a Telegram set and returns its name. A name is kept for
// the attempt and replaced only when Telegram says it is taken, so a set
// whose creation lost its answer is found by that name.
func (s *Service) createSet(ctx context.Context, set NewSet) (string, error) {
	for range createAttempts {
		set.Name = s.setName(set.Kind)
		err := s.sets.Create(ctx, set)
		switch {
		case err == nil:
			return set.Name, nil
		case errors.Is(err, ErrNameTaken):
			continue
		case definitive(err):
			return "", fmt.Errorf("create sticker set: %w", err)
		}
		if err := s.settleCreate(ctx, set, err); err != nil {
			return "", err
		}
		return set.Name, nil
	}
	return "", fmt.Errorf("create sticker set: %w", ErrNameTaken)
}

// settleCreate reads back a set whose creation got no clear answer. No such
// set: Telegram did not create it, and createErr stands, so the user may
// retry. A set with the asked title, kind and number of stickers is the one
// created: it is adopted. Anything else is ErrUnconfirmed, and the set is
// neither adopted nor deleted, since the bot cannot tell what it is.
func (s *Service) settleCreate(ctx context.Context, set NewSet, createErr error) error {
	ctx, cancel := settleCtx(ctx)
	defer cancel()
	got, err := s.sets.Get(ctx, set.Name)
	switch {
	case errors.Is(err, ErrSetGone):
		return fmt.Errorf("create sticker set: %w", createErr)
	case err != nil:
		return fmt.Errorf("create sticker set %s: %w: %w; read back: %w", set.Name, ErrUnconfirmed, createErr, err)
	case got.Title != set.Title || got.Kind != set.Kind || len(got.Stickers) != len(set.Stickers):
		return fmt.Errorf("create sticker set %s: %w: %w; read back another set", set.Name, ErrUnconfirmed, createErr)
	}
	s.log.WarnContext(ctx, "sticker set created despite an error", "set", set.Name, "err", createErr)
	return nil
}

// dropSet deletes a set the database did not store. The request may have
// expired while the pack was stored, so it runs on a settling context.
func (s *Service) dropSet(ctx context.Context, name string) error {
	ctx, cancel := settleCtx(ctx)
	defer cancel()
	if err := s.sets.DeleteSet(ctx, name); err != nil && !errors.Is(err, ErrSetGone) {
		return fmt.Errorf("delete sticker set: %w", err)
	}
	return nil
}
