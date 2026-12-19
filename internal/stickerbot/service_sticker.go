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
	if settings.NextTitle != "" {
		return s.startPack(ctx, u, st, settings.NextTitle, settings)
	}
	cur, err := s.repo.CurrentPack(ctx, u.ID)
	if errors.Is(err, ErrNotFound) {
		return s.startPack(ctx, u, st, s.titles.Stickers, settings)
	}
	if err != nil {
		return Added{}, fmt.Errorf("current pack: %w", err)
	}

	err = s.sets.Add(ctx, u.TgID, cur.Name, st)
	switch {
	case errors.Is(err, ErrSetFull):
		return s.startPack(ctx, u, st, nextTitle(s.baseTitle(cur.Title)), settings)
	case errors.Is(err, ErrSetGone):
		// The user deleted the set in @Stickers: forget it, keep its title.
		if err := s.repo.DeletePack(ctx, u.ID, cur.ID); err != nil {
			return Added{}, fmt.Errorf("forget deleted pack: %w", err)
		}
		return s.startPack(ctx, u, st, s.baseTitle(cur.Title), settings)
	case err != nil:
		return Added{}, fmt.Errorf("add sticker: %w", err)
	}
	cur, last, _, err := s.syncCount(ctx, u, cur, cur.Count+1)
	return Added{Pack: cur, StickerFileID: last}, err
}

// startPack creates a sticker set with the first sticker and makes it current.
func (s *Service) startPack(ctx context.Context, u User, st InputSticker, base string, set Settings) (Added, error) {
	title := s.packTitle(base, set.Pro(s.now()))
	name, err := s.createSet(ctx, NewSet{
		User: u.TgID, Kind: KindStickers, Title: title, Stickers: []InputSticker{st},
	})
	if err != nil {
		return Added{}, err
	}
	p, err := s.repo.CreatePack(ctx, NewPack{User: u.ID, Kind: KindStickers, Name: name, Title: title, Count: 1})
	if err != nil {
		s.dropSet(ctx, name)
		return Added{}, fmt.Errorf("store pack: %w", err)
	}
	return Added{Pack: p, NewPack: true, StickerFileID: lastSticker(ctx, s, name)}, nil
}

// syncCount stores the number of stickers Telegram has in the set: the user
// may add or remove stickers in @Stickers, so Telegram is the source of truth.
// It returns the pack with the count, the newest sticker's file id ("" if
// unknown) and whether the set is gone or empty. guess is stored if Telegram
// does not answer.
func (s *Service) syncCount(ctx context.Context, u User, p Pack, guess int) (Pack, string, bool, error) {
	set, err := s.sets.Get(ctx, p.Name)
	if errors.Is(err, ErrSetGone) || (err == nil && len(set.Stickers) == 0) {
		return p, "", true, nil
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
		return p, last, false, fmt.Errorf("store sticker count: %w", err)
	}
	return p, last, false, nil
}

// lastSticker is the file id of the set's newest sticker, "" if unknown.
func lastSticker(ctx context.Context, s *Service, name string) string {
	set, err := s.sets.Get(ctx, name)
	if err != nil || len(set.Stickers) == 0 {
		return ""
	}
	return set.Stickers[len(set.Stickers)-1].FileID
}

// dropSet deletes a set the database does not know about, best effort.
func (s *Service) dropSet(ctx context.Context, name string) {
	if err := s.sets.DeleteSet(ctx, name); err != nil && !errors.Is(err, ErrSetGone) {
		s.log.WarnContext(ctx, "delete orphan sticker set", "err", err)
	}
}

// OwnPack finds the user's pack by its set name: a sticker the user sends from
// it gets a delete button instead of "add to my pack". ErrNotFound otherwise.
func (s *Service) OwnPack(ctx context.Context, u User, setName string) (Pack, error) {
	p, err := s.repo.PackByName(ctx, u.ID, setName)
	if err != nil {
		return Pack{}, fmt.Errorf("pack by name: %w", err)
	}
	return p, nil
}

// DeleteSticker removes a sticker from one of the user's packs and returns the
// pack with its new count. Removing the last sticker deletes the set in
// Telegram, so the pack is forgotten then.
func (s *Service) DeleteSticker(ctx context.Context, u User, setName, fileID string) (Pack, error) {
	unlock, err := s.locks.lock(ctx, u.ID)
	if err != nil {
		return Pack{}, err
	}
	defer unlock()

	p, err := s.repo.PackByName(ctx, u.ID, setName)
	if err != nil {
		return Pack{}, fmt.Errorf("pack by name: %w", err)
	}
	if err := s.sets.DeleteSticker(ctx, fileID); err != nil {
		return Pack{}, fmt.Errorf("delete sticker: %w", err)
	}
	p, _, gone, err := s.syncCount(ctx, u, p, p.Count-1)
	if err != nil || !gone {
		return p, err
	}
	if err := s.repo.DeletePack(ctx, u.ID, p.ID); err != nil {
		return Pack{}, fmt.Errorf("forget empty pack: %w", err)
	}
	p.Count = 0
	return p, nil
}
