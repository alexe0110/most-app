package feedback

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/platform/tg"
)

// MaxPerHour caps the requests of one user per hour, so a stuck finger or a
// script cannot flood the support chat. An album counts as one.
const MaxPerHour = 5

// DefaultAlbumDebounce is how long after the last part a Telegram album is
// taken as whole: its parts come as separate updates, close together.
const DefaultAlbumDebounce = 1500 * time.Millisecond

const (
	// limitWindow is the hour of MaxPerHour.
	limitWindow = time.Hour
	// pendingTTL is how long the desk waits for the user to write after the prompt.
	pendingTTL = 10 * time.Minute
	// groupTTL covers the parts of one album that arrive after the first.
	groupTTL = time.Minute
	// maxParts is the size of a Telegram album; further parts are ignored.
	maxParts = 10
)

// ErrNotFound is what Store.Author returns for a message of the support chat
// that no user of the bot stands behind.
var ErrNotFound = errors.New("feedback message not found")

// Store keeps the links between the messages in the support chat and the users
// who wrote them. Each bot implements it over its own storage, so a bot finds
// only its own requests. user is the bot's internal user id, the one its
// middleware puts in ctx (tg.UserIDFromContext).
type Store interface {
	// CountSince counts the user's requests (not messages) made since the given time.
	CountSince(ctx context.Context, user string, since time.Time) (int, error)
	// Record stores the messages one request left in the support chat: the
	// header and the copies.
	Record(ctx context.Context, user string, chatID int64, msgIDs []int) error
	// Author returns the Telegram id of the user behind a message of the support
	// chat, or ErrNotFound if it is unknown or the user is deleted. It only reads.
	Author(ctx context.Context, chatID int64, msgID int) (tgUserID int64, err error)
}

// Tracker hears of a request that went through whole; a request that stopped
// halfway is not reported. source is Entry.Source.
type Tracker interface {
	FeedbackSent(ctx context.Context, user, source string)
}

// AfterFunc schedules f to run after d and returns a function that cancels it
// (reporting whether it was cancelled in time), like time.AfterFunc.
type AfterFunc func(d time.Duration, f func()) (stop func() bool)

// Texts are the bot's words; the desk never makes up a text of its own.
type Texts struct {
	Prompt      string // asks the user to write, under the cancel button
	Cancel      string // the cancel button
	Canceled    string // replaces the prompt after a cancel
	Unavailable string // no support chat is configured
	Unsupported string // the message is media the team can't take
	Limit       string // MaxPerHour reached
	Sent        string // the whole request reached the team
	Failed      string // it did not, or only partly
	// Header is the note above a request in the support chat, a format string:
	// Telegram id (%d), @username, language, Entry.Context, send time (UTC).
	Header string
	// NoValue stands for a missing username, language or context in the header.
	NoValue string
	// Answer comes before the copy of a staff reply in the user's chat.
	Answer string
	// What the staff hear after answering a user.
	Delivered    string
	Blocked      string // the user blocked the bot
	NotFound     string // the replied message leads to no user
	NotDelivered string // any other failure
}

// Config builds a Desk.
type Config struct {
	// Chat is where requests go and replies come from: a private chat or a
	// group, whose members are the staff. Zero turns feedback off.
	Chat  int64
	Store Store
	Texts Texts
	// CancelData is the callback data of the prompt's cancel button; the bot
	// routes it to Desk.Cancel.
	CancelData string
	// After times the end of an album: the bot passes the timer of its other
	// albums, so one test hook drives both. Nil: time.AfterFunc.
	After AfterFunc
	// AlbumDebounce is how long after the last part an album is sent; zero:
	// DefaultAlbumDebounce.
	AlbumDebounce time.Duration
	Log           *slog.Logger
	// Now is the clock; nil: time.Now.
	Now func() time.Time
	// Tracker is optional.
	Tracker Tracker
}

// Entry is where a request started, as the bot sees it. Nothing the user
// writes is ever kept in it.
type Entry struct {
	// Source is the bot's code of the entry point. It reaches Tracker, so only
	// the bot's own constants belong here.
	Source string
	// Context is the line the header shows about where the request came from,
	// rendered by the bot.
	Context string
	// Prompt replaces Texts.Prompt for this entry point; empty: Texts.Prompt.
	Prompt string
	// promptMsgID is the prompt, to drop its cancel button once the message is sent.
	promptMsgID int
}

// Desk runs the support flow of one bot. Its state is memory only: a restart
// forgets who was about to write, and their next message is handled as usual.
type Desk struct {
	chat       int64
	store      Store
	tracker    Tracker
	texts      Texts
	cancelData string
	log        *slog.Logger
	now        func() time.Time
	// pending: users whose next message is feedback, keyed by Telegram id. A lost
	// entry (restart, TTL) only means the next message is handled as usual.
	pending *tg.TTLMap[int64, Entry]
	// groups: albums being sent, keyed by groupKey, so the parts after the first
	// find the mode that the first one took.
	groups *tg.TTLMap[string, Entry]
	claim  sync.Mutex // makes taking the mode for an album atomic
	albums *buffer
}

// New makes the desk of one bot.
func New(cfg Config) *Desk {
	now, after, debounce := cfg.Now, cfg.After, cfg.AlbumDebounce
	if now == nil {
		now = time.Now
	}
	if after == nil {
		after = func(d time.Duration, f func()) func() bool { return time.AfterFunc(d, f).Stop }
	}
	if debounce <= 0 {
		debounce = DefaultAlbumDebounce
	}
	return &Desk{
		chat: cfg.Chat, store: cfg.Store, tracker: cfg.Tracker, texts: cfg.Texts, cancelData: cfg.CancelData,
		log: cfg.Log, now: now,
		pending: tg.NewTTLMap[int64, Entry](pendingTTL, tg.MaxStoreEntries, now),
		groups:  tg.NewTTLMap[string, Entry](groupTTL, tg.MaxStoreEntries, now),
		albums:  newBuffer(after, debounce),
	}
}

// Enabled reports whether a support chat is configured. A bot ends its other
// dialogues before Start only when it is: with feedback off they stay.
func (d *Desk) Enabled() bool { return d.chat != 0 }

// Start asks the user to write and arms the mode. With feedback off, or the
// limit already reached, it says so instead and arms nothing. chatID is the
// user's private chat, tgUser their Telegram id.
func (d *Desk) Start(ctx context.Context, b *bot.Bot, chatID, tgUser int64, e Entry) {
	out := d.out(b)
	if !d.Enabled() {
		out.Send(ctx, chatID, d.texts.Unavailable)
		return
	}
	if user, known := tg.UserIDFromContext(ctx); known && d.limited(ctx, out, chatID, user) {
		return
	}
	prompt := d.texts.Prompt
	if e.Prompt != "" {
		prompt = e.Prompt
	}
	e.promptMsgID = out.Send(ctx, chatID, prompt, tg.WithKeyboard(d.cancelKeyboard()))
	d.pending.Set(tgUser, e)
}

// limited tells the user at once when the limit is reached, instead of letting
// them write a message that would be refused. The check is repeated at send
// time; a failed check is left to that second one.
func (d *Desk) limited(ctx context.Context, out tg.Sender, chatID int64, user string) bool {
	if err := d.checkLimit(ctx, user); !errors.Is(err, errLimit) {
		return false
	}
	out.Send(ctx, chatID, d.texts.Limit)
	return true
}

// Cancel leaves the mode after the prompt's cancel button; msg is the prompt,
// nil when Telegram no longer gives it.
func (d *Desk) Cancel(ctx context.Context, b *bot.Bot, tgUser int64, msg *models.Message) {
	d.pending.Delete(tgUser)
	if msg != nil {
		d.out(b).Edit(ctx, msg.Chat.ID, msg.ID, d.texts.Canceled, tg.WithKeyboard(nil))
	}
}

// Active reports whether the user is in the mode: their next message is feedback.
func (d *Desk) Active(tgUser int64) bool {
	_, ok := d.pending.Get(tgUser)
	return ok
}

// Drop leaves the mode of the user without a word: the bot calls it when the
// user turns to anything else (a command, another button).
func (d *Desk) Drop(tgUser int64) { d.pending.Delete(tgUser) }

func (d *Desk) cancelKeyboard() *models.InlineKeyboardMarkup {
	return &models.InlineKeyboardMarkup{InlineKeyboard: [][]models.InlineKeyboardButton{{
		{Text: d.texts.Cancel, CallbackData: d.cancelData},
	}}}
}

// out is the one way the desk talks to Telegram's message API.
func (d *Desk) out(b *bot.Bot) tg.Sender { return tg.NewSender(b, d.log) }

// Reset forgets prompts and album routing after the previous intake has drained.
func (d *Desk) Reset() {
	d.pending.Clear()
	d.groups.Clear()
}
