package stickerbottest

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"github.com/alexe0110/most-app/internal/stickerbot"
)

// maxEmojiSet is Telegram's size of a custom-emoji set.
const maxEmojiSet = 200

// FakeSets is Telegram's sticker set API in memory, with its limits.
type FakeSets struct {
	mu   sync.Mutex // guards every field
	seq  int
	Sets map[string]*FakeSet
	// Taken are names Telegram reports as occupied by someone else.
	Taken map[string]bool
	// TakeNext makes this many next Create calls report a taken name.
	TakeNext int
	// Err fails the named method ("Upload", "Create", "Add", "Get",
	// "DeleteSticker", "DeleteSet") with the error.
	Err map[string]error
	// Calls counts calls by method name.
	Calls map[string]int
}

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
	return &FakeSets{Sets: map[string]*FakeSet{}, Taken: map[string]bool{}, Err: map[string]error{}, Calls: map[string]int{}}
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

func (f *FakeSets) call(op string) error {
	f.Calls[op]++
	return f.Err[op]
}

func (f *FakeSets) Upload(_ context.Context, _ int64, png []byte) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.call("Upload"); err != nil {
		return "", err
	}
	if len(png) == 0 {
		return "", fmt.Errorf("empty file")
	}
	f.seq++
	return fmt.Sprintf("upload-%d", f.seq), nil
}

func (f *FakeSets) Create(_ context.Context, s stickerbot.NewSet) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.call("Create"); err != nil {
		return err
	}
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
	return nil
}

func (f *FakeSets) appendLocked(set *FakeSet, st stickerbot.InputSticker) {
	f.seq++
	ss := stickerbot.SetSticker{FileID: fmt.Sprintf("sticker-%d", f.seq)}
	if set.Kind == stickerbot.KindMosaic {
		ss.CustomEmojiID = fmt.Sprintf("emoji-%d", f.seq)
	}
	set.Stickers = append(set.Stickers, ss)
	set.Emoji = append(set.Emoji, st.Emoji)
}

func (f *FakeSets) Add(_ context.Context, user int64, name string, st stickerbot.InputSticker) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.call("Add"); err != nil {
		return err
	}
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
	return nil
}

func (f *FakeSets) Get(_ context.Context, name string) (stickerbot.Set, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.call("Get"); err != nil {
		return stickerbot.Set{}, err
	}
	set, ok := f.Sets[name]
	if !ok {
		return stickerbot.Set{}, stickerbot.ErrSetGone
	}
	return stickerbot.Set{Stickers: append([]stickerbot.SetSticker(nil), set.Stickers...)}, nil
}

func (f *FakeSets) DeleteSticker(_ context.Context, fileID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.call("DeleteSticker"); err != nil {
		return err
	}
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
			return nil
		}
	}
	return stickerbot.ErrStickerGone
}

func (f *FakeSets) DeleteSet(_ context.Context, name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.call("DeleteSet"); err != nil {
		return err
	}
	if _, ok := f.Sets[name]; !ok {
		return stickerbot.ErrSetGone
	}
	delete(f.Sets, name)
	return nil
}

// Fill adds n stickers to a set directly, as if the user did it in @Stickers.
func (f *FakeSets) Fill(name string, n int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for range n {
		f.appendLocked(f.Sets[name], stickerbot.InputSticker{Emoji: []string{"🙂"}})
	}
}
