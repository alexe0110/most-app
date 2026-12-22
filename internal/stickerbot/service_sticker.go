package stickerbot

import (
	"context"
	"errors"
	"fmt"

	"github.com/alexe0110/most-app/internal/platform/admission"
)

// Added is the result of AddSticker.
type Added struct {
	Pack Pack
	// NewPack is set when the sticker started a pack: the user's first, after
	// /newpack, or because the current one was full or deleted in Telegram.
	NewPack bool
	// StickerFileID is the sticker as it now is in the pack, to show it back;
	// empty if Telegram did not return the set.
	StickerFileID string
}

// AddSticker turns a Telegram file (a photo, an image document or a static
// sticker) into a sticker in the user's current pack, starting a new pack when
// there is none, the user asked for one with a title, or the pack is full or gone.
func (s *Service) AddSticker(ctx context.Context, u User, fileID string, emoji []string) (Added, error) {
	if len(emoji) == 0 || len(emoji) > MaxEmoji {
		return Added{}, ErrBadEmoji
	}
	reservation, err := s.media.Reserve(ctx, string(u.ID), admission.Single)
	if err != nil {
		return Added{}, err
	}
	defer reservation.Cancel()
	unlock, err := s.locks.lock(ctx, u.ID)
	if err != nil {
		return Added{}, err
	}
	defer unlock()

	ctx, release, err := reservation.Acquire(ctx)
	if err != nil {
		return Added{}, err
	}
	defer release()

	data, err := s.files.Download(ctx, fileID)
	if err != nil {
		return Added{}, err
	}
	img, err := s.conv.Sticker(ctx, data)
	if err != nil {
		return Added{}, fmt.Errorf("convert image: %w", err)
	}
	uploaded, err := s.sets.Upload(ctx, u.TgID, img)
	if err != nil {
		return Added{}, fmt.Errorf("upload sticker: %w", err)
	}
	st := InputSticker{FileID: uploaded, Emoji: emoji}

	settings, err := s.repo.Settings(ctx, u.ID)
	if err != nil {
		return Added{}, fmt.Errorf("settings: %w", err)
	}
	pro := settings.Pro(s.now())
	if settings.NextTitle != "" {
		return s.startPack(ctx, u, st, s.packTitle(settings.NextTitle, pro), packContinuation{})
	}
	cur, err := s.repo.CurrentPack(ctx, u.ID)
	if errors.Is(err, ErrNotFound) {
		return s.startPack(ctx, u, st, s.packTitle(s.titles.Stickers, pro), packContinuation{})
	}
	if err != nil {
		return Added{}, fmt.Errorf("current pack: %w", err)
	}
	return s.addToCurrent(ctx, u, cur, st, pro)
}

// addToCurrent appends the sticker to the current pack, or starts the next
// pack when it is full or gone. The set is read first, so an add that loses
// its answer is settled by the number of stickers instead of repeated.
func (s *Service) addToCurrent(ctx context.Context, u User, cur Pack, st InputSticker, pro bool) (Added, error) {
	before := -1 // stickers in the set before the add; -1 if unknown
	set, err := s.sets.Get(ctx, cur.Name)
	switch {
	case errors.Is(err, ErrSetGone): // nothing to add to: a new set below
	case ctx.Err() != nil: // the request expired before the add was sent
		return Added{}, fmt.Errorf("add sticker: %w", ctx.Err())
	case err == nil:
		before = len(set.Stickers)
		err = s.sets.Add(ctx, u.TgID, cur.Name, st)
	default:
		s.log.WarnContext(ctx, "read sticker set before add", "set", cur.Name, "err", err)
		err = s.sets.Add(ctx, u.TgID, cur.Name, st)
	}
	switch {
	case errors.Is(err, ErrSetFull):
		counted, err := s.generatedCounter(ctx, u, cur)
		if err != nil {
			return Added{}, err
		}
		return s.startPack(ctx, u, st, s.packTitle(nextTitle(s.baseTitle(cur.Title), counted), pro), packContinuation{continued: true})
	case errors.Is(err, ErrSetGone):
		// The user deleted the set in @Stickers: the new set keeps its title
		// and its pack replaces this one.
		return s.startPack(ctx, u, st, s.packTitle(s.baseTitle(cur.Title), pro), packContinuation{continued: s.continuedPack(cur), replaces: cur.ID})
	case err != nil && definitive(err):
		return Added{}, fmt.Errorf("add sticker: %w", err)
	case err != nil:
		if err := s.settleAdd(ctx, cur.Name, before, err); err != nil {
			return Added{}, err
		}
	}
	guess := cur.Count + 1
	if before >= 0 {
		guess = before + 1
	}
	cur, last, _ := s.syncCount(ctx, u, cur, guess)
	return Added{Pack: cur, StickerFileID: last}, nil
}

// settleAdd reads the set back after an add that got no clear answer. Only
// one sticker more than before counts: Telegram added it. Anything else is
// ErrUnconfirmed: as many as before, or no set, is no proof, since the
// request may still land in Telegram. The stored count is no reference
// either: the user may have edited the set in @Stickers since.
func (s *Service) settleAdd(ctx context.Context, name string, before int, addErr error) error {
	if before < 0 {
		return fmt.Errorf("add sticker to %s: %w: %w", name, ErrUnconfirmed, addErr)
	}
	ctx, cancel := settleCtx(ctx)
	defer cancel()
	set, err := s.sets.Get(ctx, name)
	switch {
	case err != nil:
		return fmt.Errorf("add sticker to %s: %w: %w; read back: %w", name, ErrUnconfirmed, addErr, err)
	case len(set.Stickers) != before+1:
		return fmt.Errorf("add sticker to %s: %w: %w; %d stickers, %d before",
			name, ErrUnconfirmed, addErr, len(set.Stickers), before)
	}
	s.log.WarnContext(ctx, "sticker added despite an error", "set", name, "err", addErr)
	return nil
}

type packContinuation struct {
	continued bool
	replaces  PackID
}

// startPack creates a sticker set with the first sticker and makes its pack
// current. replaces is the pack whose set is gone, "" if none: it is
// forgotten together with storing the new one.
func (s *Service) startPack(ctx context.Context, u User, st InputSticker, title string, continuation packContinuation) (Added, error) {
	p, err := s.createPack(ctx,
		NewSet{User: u.TgID, Kind: KindStickers, Title: title, Stickers: []InputSticker{st}},
		NewPack{User: u.ID, Replaces: continuation.replaces}, continuation.continued)
	if err != nil {
		return Added{}, err
	}
	return Added{Pack: p, NewPack: true, StickerFileID: lastSticker(ctx, s, p.Name)}, nil
}

// syncCount stores the number of stickers Telegram has in the set: the user
// may add or remove stickers in @Stickers, so Telegram is the source of truth.
// It returns the pack with the count, the newest sticker's file id ("" if
// unknown) and whether the set is gone or empty. guess is stored if Telegram
// does not answer.
func (s *Service) syncCount(ctx context.Context, u User, p Pack, guess int) (Pack, string, bool) {
	set, err := s.sets.Get(ctx, p.Name)
	if errors.Is(err, ErrSetGone) || (err == nil && len(set.Stickers) == 0) {
		return p, "", true
	}
	p.Count = guess
	last := ""
	if err != nil {
		s.log.WarnContext(ctx, "read sticker set", "err", err)
	} else {
		p.Count = len(set.Stickers)
		last = set.Stickers[len(set.Stickers)-1].FileID
	}
	if err := s.repo.SetPackCount(ctx, u.ID, p.ID, p.Count); err != nil {
		// The count is a cache of Telegram's, fixed by the next change. An
		// error here would make the user repeat what Telegram already did.
		s.log.WarnContext(ctx, "store sticker count", "err", err)
	}
	return p, last, false
}

// lastSticker is the file id of the set's newest sticker, "" if unknown.
func lastSticker(ctx context.Context, s *Service, name string) string {
	set, err := s.sets.Get(ctx, name)
	if err != nil || len(set.Stickers) == 0 {
		return ""
	}
	return set.Stickers[len(set.Stickers)-1].FileID
}
