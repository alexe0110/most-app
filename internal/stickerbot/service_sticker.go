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
	// Replaced is the pack the new one took the place of, since its set was
	// deleted in Telegram; "" if none.
	Replaced PackID
	// Sticker is the added sticker as the set has it, to show it back and to
	// undo the addition; zero if it is not certain which one that is.
	Sticker SetSticker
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

	img, err := s.renderSticker(ctx, fileID)
	if err != nil {
		return Added{}, err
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
// its answer is settled by the number of stickers instead of repeated, and the
// added sticker is told from the ones that were there.
func (s *Service) addToCurrent(ctx context.Context, u User, cur Pack, st InputSticker, pro bool) (Added, error) {
	var before *Set // nil if unknown
	set, err := s.sets.Get(ctx, cur.Name)
	switch {
	case errors.Is(err, ErrSetGone): // nothing to add to: a new set below
	case ctx.Err() != nil: // the request expired before the add was sent
		return Added{}, fmt.Errorf("add sticker: %w", ctx.Err())
	case err == nil:
		before = &set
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
		after, err := s.settleAdd(ctx, cur.Name, before, err)
		if err != nil {
			return Added{}, err
		}
		ctx, cancel := settleCtx(ctx)
		defer cancel()
		return Added{Pack: s.storeCount(ctx, u, cur, len(after.Stickers)), Sticker: addedSticker(before, after)}, nil
	}
	// The sticker is in the set: the rest is settled even if the request expired.
	ctx, cancel := settleCtx(ctx)
	defer cancel()
	guess := cur.Count + 1
	if before != nil {
		guess = len(before.Stickers) + 1
	}
	cur, after, _ := s.syncCount(ctx, u, cur, guess)
	return Added{Pack: cur, Sticker: addedSticker(before, after)}, nil
}

// addedSticker tells which sticker an add brought: the only one of the set
// after it that the set before it, nil if unknown, did not have, all the others
// still there. The zero SetSticker means it is not certain: a set was not read,
// the user changed it meanwhile, or it already had the same picture. The place
// in the set proves nothing.
func addedSticker(before *Set, after Set) SetSticker {
	if before == nil || len(after.Stickers) != len(before.Stickers)+1 {
		return SetSticker{}
	}
	left := make(map[string]int, len(before.Stickers)) // stickers of before not met yet
	for _, st := range before.Stickers {
		left[st.UniqueID]++
	}
	var added []SetSticker
	for _, st := range after.Stickers {
		if left[st.UniqueID] > 0 {
			left[st.UniqueID]--
			continue
		}
		added = append(added, st)
	}
	if len(added) != 1 || added[0].UniqueID == "" {
		return SetSticker{}
	}
	if _, had := before.Sticker(added[0].UniqueID); had {
		return SetSticker{}
	}
	return added[0]
}

// settleAdd reads the set back after an add that got no clear answer and
// returns it. Only one sticker more than before counts: Telegram added it.
// Anything else is ErrUnconfirmed: as many as before, or no set, is no proof,
// since the request may still land in Telegram. The stored count is no
// reference either: the user may have edited the set in @Stickers since.
func (s *Service) settleAdd(ctx context.Context, name string, before *Set, addErr error) (Set, error) {
	if before == nil {
		return Set{}, fmt.Errorf("add sticker to %s: %w: %w", name, ErrUnconfirmed, addErr)
	}
	ctx, cancel := settleCtx(ctx)
	defer cancel()
	set, err := s.sets.Get(ctx, name)
	switch {
	case err != nil:
		return Set{}, fmt.Errorf("add sticker to %s: %w: %w; read back: %w", name, ErrUnconfirmed, addErr, err)
	case len(set.Stickers) != len(before.Stickers)+1:
		return Set{}, fmt.Errorf("add sticker to %s: %w: %w; %d stickers, %d before",
			name, ErrUnconfirmed, addErr, len(set.Stickers), len(before.Stickers))
	}
	s.log.WarnContext(ctx, "sticker added despite an error", "set", name, "err", addErr)
	return set, nil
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
	ctx, cancel := settleCtx(ctx) // the pack is made, whatever becomes of the request
	defer cancel()
	set, err := s.sets.Get(ctx, p.Name)
	if err != nil {
		s.log.WarnContext(ctx, "read new sticker set", "err", err)
	}
	return Added{Pack: p, NewPack: true, Replaced: continuation.replaces, Sticker: addedSticker(&Set{}, set)}, nil
}

// syncCount stores the number of stickers Telegram has in the set: the user
// may add or remove stickers in @Stickers, so Telegram is the source of truth.
// It returns the pack with the count, the set as read (empty if Telegram does
// not answer; then guess is stored) and whether the set is gone or empty.
func (s *Service) syncCount(ctx context.Context, u User, p Pack, guess int) (Pack, Set, bool) {
	set, err := s.sets.Get(ctx, p.Name)
	if errors.Is(err, ErrSetGone) || (err == nil && len(set.Stickers) == 0) {
		return p, Set{}, true
	}
	if err != nil {
		s.log.WarnContext(ctx, "read sticker set", "err", err)
		return s.storeCount(ctx, u, p, guess), Set{}, false
	}
	return s.storeCount(ctx, u, p, len(set.Stickers)), set, false
}

// storeCount stores the pack's number of stickers and returns the pack with it.
func (s *Service) storeCount(ctx context.Context, u User, p Pack, count int) Pack {
	p.Count = count
	if err := s.repo.SetPackCount(ctx, u.ID, p.ID, count); err != nil {
		// The count is a cache of Telegram's, fixed by the next change. An
		// error here would make the user repeat what Telegram already did.
		s.log.WarnContext(ctx, "store sticker count", "err", err)
	}
	return p
}
