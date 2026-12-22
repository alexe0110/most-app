package stickerbottest

import (
	"bytes"
	"context"
	"fmt"
	"image/png"
	"slices"
	"strings"
	"sync"

	"github.com/alexe0110/most-app/internal/stickerbot"
)

// maxEmojiSet is Telegram's size of a custom-emoji set.
const maxEmojiSet = 200

// FakeSets is Telegram's sticker set API in memory, with its limits. Its Script
// scripts the methods "Upload", "Create", "Add", "Get", "DeleteSticker",
// "DeleteSet", "SetTitle", "SetStickerCover" and "SetEmojiCover".
type FakeSets struct {
	Script
	mu   sync.Mutex // guards every field below
	seq  int
	Sets map[string]*FakeSet
	// Taken are names Telegram reports as occupied by someone else.
	Taken map[string]bool
	// TakeNext makes this many next Create calls report a taken name.
	TakeNext int
	// NextUnique is the unique id of the next added sticker instead of a new
	// one: Telegram may know the same picture by the id it already has.
	NextUnique string
	// RenewFileIDs gives every sticker of a set a new file id on each Get, and
	// the earlier ones stop working.
	RenewFileIDs bool
	// StickerCovers and EmojiCovers are the covers Telegram accepted, oldest
	// first; one without a PNG or an emoji id is a reset.
	StickerCovers []StickerCover
	EmojiCovers   []EmojiCover
}

// StickerCover is an accepted SetStickerCover call.
type StickerCover struct {
	User int64
	Name string
	PNG  []byte
}

// EmojiCover is an accepted SetEmojiCover call.
type EmojiCover struct{ Name, EmojiID string }

// FakeSet is one set as Telegram stores it.
type FakeSet struct {
	Owner    int64
	Kind     stickerbot.Kind
	Title    string
	Stickers []stickerbot.SetSticker
	Emoji    [][]string
}

var _ stickerbot.Sets = (*FakeSets)(nil)

// NewFakeSets returns an empty Telegram.
func NewFakeSets() *FakeSets {
	return &FakeSets{Sets: map[string]*FakeSet{}, Taken: map[string]bool{}}
}

// Set returns a copy of a set, nil if it does not exist.
func (f *FakeSets) Set(name string) *FakeSet {
	f.mu.Lock()
	defer f.mu.Unlock()
	s, ok := f.Sets[name]
	if !ok {
		return nil
	}
	c := *s
	c.Stickers = append([]stickerbot.SetSticker(nil), s.Stickers...)
	return &c
}

// Sizes lists how many stickers each set holds, smallest first; nil when
// there are no sets.
func (f *FakeSets) Sizes() []int {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []int
	for _, s := range f.Sets {
		out = append(out, len(s.Stickers))
	}
	slices.Sort(out)
	return out
}

// Names lists the names of the sets, sorted.
func (f *FakeSets) Names() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]string, 0, len(f.Sets))
	for name := range f.Sets {
		out = append(out, name)
	}
	slices.Sort(out)
	return out
}

func (f *FakeSets) Upload(ctx context.Context, _ int64, png []byte) (string, error) {
	if err := f.before(ctx, "Upload"); err != nil {
		return "", err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(png) == 0 {
		return "", fmt.Errorf("empty file")
	}
	f.seq++
	if err := f.after("Upload"); err != nil {
		return "", err
	}
	return fmt.Sprintf("upload-%d", f.seq), nil
}

func (f *FakeSets) Create(ctx context.Context, s stickerbot.NewSet) error {
	if err := f.before(ctx, "Create"); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.TakeNext > 0 {
		f.TakeNext--
		return stickerbot.ErrNameTaken
	}
	if _, ok := f.Sets[s.Name]; ok || f.Taken[s.Name] {
		return stickerbot.ErrNameTaken
	}
	if !strings.Contains(s.Name, "_by_") {
		return fmt.Errorf("bad set name %q", s.Name)
	}
	if len(s.Stickers) == 0 || len(s.Stickers) > 50 || len([]rune(s.Title)) > stickerbot.MaxTitleLen {
		return fmt.Errorf("bad set")
	}
	set := &FakeSet{Owner: s.User, Kind: s.Kind, Title: s.Title}
	for _, st := range s.Stickers {
		f.appendLocked(set, st)
	}
	f.Sets[s.Name] = set
	return f.after("Create")
}

func (f *FakeSets) appendLocked(set *FakeSet, st stickerbot.InputSticker) {
	f.seq++
	ss := stickerbot.SetSticker{FileID: fmt.Sprintf("sticker-%d", f.seq), UniqueID: fmt.Sprintf("unique-%d", f.seq)}
	if f.NextUnique != "" {
		ss.UniqueID, f.NextUnique = f.NextUnique, ""
	}
	if set.Kind == stickerbot.KindMosaic {
		ss.CustomEmojiID = fmt.Sprintf("emoji-%d", f.seq)
	}
	set.Stickers = append(set.Stickers, ss)
	set.Emoji = append(set.Emoji, st.Emoji)
}

func (f *FakeSets) Add(ctx context.Context, user int64, name string, st stickerbot.InputSticker) error {
	if err := f.before(ctx, "Add"); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	set, ok := f.Sets[name]
	if !ok || set.Owner != user {
		return stickerbot.ErrSetGone
	}
	limit := stickerbot.MaxPackStickers
	if set.Kind == stickerbot.KindMosaic {
		limit = maxEmojiSet
	}
	if len(set.Stickers) >= limit {
		return stickerbot.ErrSetFull
	}
	f.appendLocked(set, st)
	return f.after("Add")
}

func (f *FakeSets) Get(ctx context.Context, name string) (stickerbot.Set, error) {
	if err := f.before(ctx, "Get"); err != nil {
		return stickerbot.Set{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	set, ok := f.Sets[name]
	if !ok {
		return stickerbot.Set{}, stickerbot.ErrSetGone
	}
	if f.RenewFileIDs {
		for i := range set.Stickers {
			f.seq++
			set.Stickers[i].FileID = fmt.Sprintf("sticker-%d", f.seq)
		}
	}
	if err := f.after("Get"); err != nil {
		return stickerbot.Set{}, err
	}
	return stickerbot.Set{
		Title: set.Title, Kind: set.Kind, Stickers: append([]stickerbot.SetSticker(nil), set.Stickers...),
	}, nil
}

func (f *FakeSets) DeleteSticker(ctx context.Context, fileID string) error {
	if err := f.before(ctx, "DeleteSticker"); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for name, set := range f.Sets {
		for i, st := range set.Stickers {
			if st.FileID != fileID {
				continue
			}
			set.Stickers = append(set.Stickers[:i], set.Stickers[i+1:]...)
			set.Emoji = append(set.Emoji[:i], set.Emoji[i+1:]...)
			if len(set.Stickers) == 0 {
				delete(f.Sets, name) // Telegram deletes an emptied set
			}
			return f.after("DeleteSticker")
		}
	}
	return stickerbot.ErrStickerGone
}

func (f *FakeSets) DeleteSet(ctx context.Context, name string) error {
	if err := f.before(ctx, "DeleteSet"); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.Sets[name]; !ok {
		return stickerbot.ErrSetGone
	}
	delete(f.Sets, name)
	return f.after("DeleteSet")
}

func (f *FakeSets) SetTitle(ctx context.Context, name, title string) error {
	if err := f.before(ctx, "SetTitle"); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	set, ok := f.Sets[name]
	if !ok {
		return stickerbot.ErrSetGone
	}
	if n := len([]rune(title)); n == 0 || n > stickerbot.MaxTitleLen {
		return stickerbot.ErrRejected
	}
	set.Title = title
	return f.after("SetTitle")
}

// SetStickerCover accepts only what the Bot API does: a cover of the user's
// own sticker pack in the documented format and size, or none.
func (f *FakeSets) SetStickerCover(ctx context.Context, user int64, name string, cover []byte) error {
	if err := f.before(ctx, "SetStickerCover"); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	set, ok := f.Sets[name]
	if !ok || set.Owner != user {
		return stickerbot.ErrSetGone
	}
	if set.Kind != stickerbot.KindStickers {
		return stickerbot.ErrRejected
	}
	if cover != nil {
		cfg, err := png.DecodeConfig(bytes.NewReader(cover))
		if err != nil || cfg.Width != stickerbot.CoverSide || cfg.Height != stickerbot.CoverSide || len(cover) > stickerbot.MaxCoverBytes {
			return fmt.Errorf("cover breaks the contract: %w", stickerbot.ErrRejected)
		}
	}
	f.StickerCovers = append(f.StickerCovers, StickerCover{User: user, Name: name, PNG: cover})
	return f.after("SetStickerCover")
}

// SetEmojiCover accepts an emoji of the same custom-emoji set, or none.
func (f *FakeSets) SetEmojiCover(ctx context.Context, name, emojiID string) error {
	if err := f.before(ctx, "SetEmojiCover"); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	set, ok := f.Sets[name]
	if !ok {
		return stickerbot.ErrSetGone
	}
	own := slices.ContainsFunc(set.Stickers, func(s stickerbot.SetSticker) bool { return s.CustomEmojiID == emojiID })
	if set.Kind != stickerbot.KindMosaic || (emojiID != "" && !own) {
		return stickerbot.ErrRejected
	}
	f.EmojiCovers = append(f.EmojiCovers, EmojiCover{Name: name, EmojiID: emojiID})
	return f.after("SetEmojiCover")
}

// Fill adds n stickers to a set directly, as if the user did it in @Stickers.
func (f *FakeSets) Fill(name string, n int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for range n {
		f.appendLocked(f.Sets[name], stickerbot.InputSticker{Emoji: []string{"🙂"}})
	}
}
