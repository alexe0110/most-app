package stickerbot

import (
	"context"
	"errors"
	"fmt"
	"slices"
)

// PackPage is a page of the user's packs of one kind; a number out of range
// gives the nearest page there is.
func (s *Service) PackPage(ctx context.Context, u User, kind Kind, number int) (PackPage, error) {
	page, err := s.listPacks(ctx, u, kind, number)
	if err != nil {
		return PackPage{}, err
	}
	current, err := s.repo.CurrentPack(ctx, u.ID)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return PackPage{}, fmt.Errorf("current pack: %w", err)
	}
	hasCurrent := err == nil
	other := KindStickers
	if kind == KindStickers {
		other = KindMosaic
		if hasCurrent {
			page.Current = &current
			// It was listed if the user switched to it between the reads.
			page.Packs = slices.DeleteFunc(page.Packs, func(p Pack) bool { return p.ID == current.ID })
		}
	}
	n, err := s.repo.CountPacks(ctx, u.ID, other)
	if err != nil {
		return PackPage{}, fmt.Errorf("count packs of the other kind: %w", err)
	}
	page.OtherKind = n > 0 || (other == KindStickers && hasCurrent)
	return page, nil
}

// listPacks reads the page without the current pack. The count and the rows are
// separate reads: a page emptied by a deletion between them is counted and
// clamped once more.
func (s *Service) listPacks(ctx context.Context, u User, kind Kind, number int) (PackPage, error) {
	page := PackPage{Kind: kind}
	for range 2 {
		total, err := s.repo.CountPacks(ctx, u.ID, kind)
		if err != nil {
			return PackPage{}, fmt.Errorf("count packs: %w", err)
		}
		pages := max(1, (total+PacksPerPage-1)/PacksPerPage)
		page.Number = min(max(number, 1), pages)
		page.Prev, page.Next = page.Number > 1, page.Number < pages
		page.Packs, err = s.repo.Packs(ctx, u.ID, kind, PacksPerPage, (page.Number-1)*PacksPerPage)
		if err != nil {
			return PackPage{}, fmt.Errorf("list packs: %w", err)
		}
		if len(page.Packs) > 0 || total == 0 {
			break
		}
	}
	return page, nil
}

// Pack finds one of the user's packs; ErrNotFound if it is not theirs or deleted.
func (s *Service) Pack(ctx context.Context, u User, id PackID) (Pack, error) {
	p, err := s.repo.Pack(ctx, u.ID, id)
	if err != nil {
		return Pack{}, fmt.Errorf("pack: %w", err)
	}
	return p, nil
}

// MakeCurrent sends the next stickers to a sticker pack; it cancels a pending
// /newpack, since the user picked where stickers go.
func (s *Service) MakeCurrent(ctx context.Context, u User, id PackID) (Pack, error) {
	unlock, err := s.locks.lock(ctx, u.ID)
	if err != nil {
		return Pack{}, err
	}
	defer unlock()

	if err := s.repo.SetCurrentPack(ctx, u.ID, id); err != nil {
		return Pack{}, fmt.Errorf("make pack current: %w", err)
	}
	return s.Pack(ctx, u, id)
}

// DeletePack deletes the set in Telegram and forgets the pack. Stickers sent
// after deleting the current pack start a new one.
func (s *Service) DeletePack(ctx context.Context, u User, id PackID) (Pack, error) {
	unlock, err := s.locks.lock(ctx, u.ID)
	if err != nil {
		return Pack{}, err
	}
	defer unlock()

	p, err := s.repo.Pack(ctx, u.ID, id)
	if err != nil {
		return Pack{}, fmt.Errorf("pack: %w", err)
	}
	if err := s.sets.DeleteSet(ctx, p.Name); err != nil && !errors.Is(err, ErrSetGone) {
		return Pack{}, fmt.Errorf("delete sticker set: %w", err)
	}
	if err := s.repo.DeletePack(ctx, u.ID, id); err != nil {
		return Pack{}, fmt.Errorf("forget pack: %w", err)
	}
	return p, nil
}

// StartNewPack makes the next sticker start a pack with the title the user typed
// and tells the exact title it will get on their plan now: ErrBadTitle if it
// cannot be one.
func (s *Service) StartNewPack(ctx context.Context, u User, typed string) (NewTitle, error) {
	base, err := CleanTitle(s.stripBot(typed))
	if err != nil {
		return NewTitle{}, err
	}
	pro, err := s.hasPro(ctx, u) // before the write: a failure must not leave a title unannounced
	if err != nil {
		return NewTitle{}, err
	}
	if err := s.setNextTitle(ctx, u, base); err != nil {
		return NewTitle{}, err
	}
	return NewTitle{Title: s.packTitle(base, pro), Room: s.titleRoom(pro)}, nil
}

// CancelNewPack clears the pending title without changing the current pack.
func (s *Service) CancelNewPack(ctx context.Context, u User) error {
	return s.setNextTitle(ctx, u, "")
}

func (s *Service) setNextTitle(ctx context.Context, u User, title string) error {
	unlock, err := s.locks.lock(ctx, u.ID)
	if err != nil {
		return err
	}
	defer unlock()
	if err := s.repo.SetNextTitle(ctx, u.ID, title); err != nil {
		return fmt.Errorf("store pending title: %w", err)
	}
	return nil
}

// Losses is what a deletion takes besides the packs and the settings: what was
// paid for and the word on unsettled mosaics. It compares with ==.
type Losses struct {
	ProUntil int64 // the end of Pro in Unix seconds; 0 without it
	PaidLeft int
	Pending  int
}

// Losses is what deleting the data now would take.
func (s ProStatus) Losses() Losses {
	l := Losses{PaidLeft: s.PaidLeft, Pending: s.Pending}
	if !s.Until.IsZero() {
		l.ProUntil = s.Until.Unix()
	}
	return l
}

// DeleteData forgets the user in this bot only: the pack list, the pending
// title, Pro, the purchased mosaics, the attempts whose outcome is not known yet
// and the events. The packs stay in Telegram, they are the user's. Payments stay,
// unlinked, because a refund needs them. A new pack list starts the free mosaic
// count over: losing control of every pack costs more than three mosaics. A
// batch must not go on for a deleted user: this waits for it to end, and the
// caller stops it first. told is what the user agreed to lose: if it is not so
// after the wait, nothing is deleted (ErrLossesChanged).
func (s *Service) DeleteData(ctx context.Context, u User, told Losses) error {
	leave, err := s.batches.lock(ctx, u.ID)
	if err != nil {
		return err
	}
	defer leave()
	unlock, err := s.locks.lock(ctx, u.ID)
	if err != nil {
		return err
	}
	defer unlock()

	st, err := s.Status(ctx, u)
	if err != nil {
		return err
	}
	if st.Losses() != told {
		return ErrLossesChanged
	}
	if err := s.repo.DeleteUserData(ctx, u.ID); err != nil {
		return fmt.Errorf("delete user data: %w", err)
	}
	return nil
}
