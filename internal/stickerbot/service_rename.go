package stickerbot

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

// titleReadTimeout bounds reading a title from Telegram before a rename: the
// user's dialogue waits meanwhile, and the title already known will do.
const titleReadTimeout = 3 * time.Second

// Rename is a new title for a pack, as the user saw it in the preview.
type Rename struct {
	Pack  PackID
	Base  string // what the user typed, cleaned, without the bot's suffix
	Title string // the exact title Telegram will show
	Old   string // the pack's title before
}

// RenamePreview is what the user confirms before a rename.
type RenamePreview struct {
	Rename
	Attributed bool // Title ends with the free plan's @bot suffix
}

// Renamed is the result of Rename: the pack under its new title or, if the
// user's plan changed the title since the preview, nothing saved and Again to
// confirm.
type Renamed struct {
	Pack  Pack
	Again *RenamePreview
}

// StartRename finds the pack to rename, with the title Telegram has: the user
// may have changed it in @Stickers, or storing an earlier rename may have failed.
// If Telegram does not answer in time, the title is the stored one.
func (s *Service) StartRename(ctx context.Context, u User, id PackID) (Pack, error) {
	unlock, err := s.locks.lock(ctx, u.ID)
	if err != nil {
		return Pack{}, err
	}
	defer unlock()

	p, err := s.Pack(ctx, u, id)
	if err != nil {
		return Pack{}, err
	}
	p, _, err = s.refreshTitle(ctx, u, p)
	return p, err
}

// refreshTitle takes the pack's title from Telegram; read reports whether
// Telegram answered, otherwise the stored title stays. A set that is gone is
// forgotten: ErrSetGone.
func (s *Service) refreshTitle(ctx context.Context, u User, p Pack) (_ Pack, read bool, _ error) {
	rctx, cancel := context.WithTimeout(ctx, titleReadTimeout)
	set, err := s.sets.Get(rctx, p.Name)
	cancel()
	switch {
	case errors.Is(err, ErrSetGone):
		return Pack{}, false, fmt.Errorf("read sticker set: %w", s.forgetGone(ctx, u, p))
	case err != nil:
		s.log.WarnContext(ctx, "read title of sticker set", "set", p.Name, "err", err)
		return p, false, nil
	case set.Title == p.Title:
		return p, true, nil
	}
	p.Title = set.Title
	if err := s.repo.SetPackTitle(ctx, u.ID, p.ID, p.Title); err != nil {
		// The stored title is a copy of Telegram's; the next rename fixes it.
		s.log.WarnContext(ctx, "store title of sticker set", "set", p.Name, "err", err)
	}
	return p, true, nil
}

// PreviewRename tells the exact title the pack would get for what the user
// typed: ErrBadTitle, or ErrSameTitle if nothing would change. shown is the
// title StartRename gave: the stored one may differ if storing it failed.
func (s *Service) PreviewRename(ctx context.Context, u User, id PackID, shown, typed string) (RenamePreview, error) {
	base, err := CleanTitle(s.stripBot(typed))
	if err != nil {
		return RenamePreview{}, err
	}
	unlock, err := s.locks.lock(ctx, u.ID)
	if err != nil {
		return RenamePreview{}, err
	}
	defer unlock()

	p, pro, err := s.packAndPlan(ctx, u, id)
	if err != nil {
		return RenamePreview{}, err
	}
	p.Title = shown
	return s.renamePreview(ctx, u, p, base, pro)
}

// stripBot drops the bot's @username from the end of a typed title, in any
// letter case, as Telegram treats usernames: packTitle adds its own.
func (s *Service) stripBot(title string) string {
	suffix := " @" + s.bot
	title = " " + strings.Join(strings.Fields(title), " ") // a title may be the username alone
	for len(title) >= len(suffix) && strings.EqualFold(title[len(title)-len(suffix):], suffix) {
		title = title[:len(title)-len(suffix)]
	}
	return title
}

func (s *Service) packAndPlan(ctx context.Context, u User, id PackID) (Pack, bool, error) {
	p, err := s.Pack(ctx, u, id)
	if err != nil {
		return Pack{}, false, err
	}
	settings, err := s.repo.Settings(ctx, u.ID)
	if err != nil {
		return Pack{}, false, fmt.Errorf("settings: %w", err)
	}
	return p, settings.Pro(s.now()), nil
}

// renamePreview previews base for p, whose title is the one the user was shown.
func (s *Service) renamePreview(ctx context.Context, u User, p Pack, base string, pro bool) (RenamePreview, error) {
	title := s.packTitle(base, pro)
	if title == p.Title {
		// The title may have changed in Telegram since, so "nothing to change"
		// is said only after reading it. Unread, the rename is offered: it is
		// harmless.
		fresh, read, err := s.refreshTitle(ctx, u, p)
		if err != nil {
			return RenamePreview{}, err
		}
		if read && title == fresh.Title {
			return RenamePreview{}, ErrSameTitle
		}
		p = fresh
	}
	return RenamePreview{Rename: Rename{Pack: p.ID, Base: base, Title: title, Old: p.Title}, Attributed: !pro}, nil
}

// Rename gives the pack the title the user confirmed: in Telegram first, then
// in the database. The pack and the plan are read again, since the preview may
// be old. Only the title changes: the set keeps its name and link.
func (s *Service) Rename(ctx context.Context, u User, want Rename) (Renamed, error) {
	unlock, err := s.locks.lock(ctx, u.ID)
	if err != nil {
		return Renamed{}, err
	}
	defer unlock()

	p, pro, err := s.packAndPlan(ctx, u, want.Pack)
	if err != nil {
		return Renamed{}, err
	}
	if s.packTitle(want.Base, pro) != want.Title {
		p.Title = want.Old
		again, err := s.renamePreview(ctx, u, p, want.Base, pro)
		if err != nil {
			return Renamed{}, err
		}
		return Renamed{Again: &again}, nil
	}
	if err := s.sets.SetTitle(ctx, p.Name, want.Title); err != nil {
		if err := s.settleTitle(ctx, u, p, want.Title, err); err != nil {
			return Renamed{}, err
		}
	}
	p.Title = want.Title
	sctx, cancel := settleCtx(ctx)
	defer cancel()
	if err := s.repo.SetPackTitle(sctx, u.ID, p.ID, p.Title); err != nil {
		// Telegram has the new title and it is the source of truth: an error
		// here would make the user repeat what is done. StartRename fixes it.
		s.log.WarnContext(ctx, "store new title of sticker set", "set", p.Name, "err", err)
	}
	return Renamed{Pack: p}, nil
}

// settleTitle settles a rename Telegram did not confirm by reading the set:
// the asked title there is a success, whatever the error was. Otherwise a
// refusal is ErrTitleRejected, and any other failure may be repeated.
func (s *Service) settleTitle(ctx context.Context, u User, p Pack, title string, setErr error) error {
	var rl *RateLimitedError
	if errors.As(setErr, &rl) {
		return fmt.Errorf("set pack title: %w", setErr)
	}
	ctx, cancel := settleCtx(ctx)
	defer cancel()
	set, err := s.sets.Get(ctx, p.Name)
	switch {
	case errors.Is(err, ErrSetGone):
		return fmt.Errorf("set pack title: %w", s.forgetGone(ctx, u, p))
	case err == nil && set.Title == title:
		s.log.WarnContext(ctx, "pack renamed despite an error", "set", p.Name, "err", setErr)
		return nil
	case err != nil && errors.Is(setErr, ErrSetGone):
		// The set may be gone, and then the title is not to blame.
		return fmt.Errorf("confirm the set is gone: %w", err)
	case definitive(setErr):
		// Kept as text: a "set is gone" here is what the read has just refuted.
		return fmt.Errorf("set pack title: %w: %v", ErrTitleRejected, setErr) //nolint:errorlint // see above
	}
	return fmt.Errorf("set pack title: %w", setErr)
}
