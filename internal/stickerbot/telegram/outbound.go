package telegram

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/platform/tg"
	"github.com/alexe0110/most-app/internal/stickerbot"
)

// Downloader fetches a Telegram file; platform/tg.Bot implements it.
type Downloader interface {
	Download(ctx context.Context, fileID string) ([]byte, string, error)
}

// Files is the stickerbot.Files port over the Bot API download.
type Files struct{ D Downloader }

var _ stickerbot.Files = Files{}

// Download fetches the file's bytes.
func (f Files) Download(ctx context.Context, fileID string) ([]byte, error) {
	data, _, err := f.D.Download(ctx, fileID)
	if errors.Is(err, tg.ErrFileTooLarge) {
		return nil, fmt.Errorf("download: %w", stickerbot.ErrFileTooLarge)
	}
	if limited := rateLimited(err); limited != nil {
		return nil, fmt.Errorf("download: %w", limited)
	}
	if err != nil {
		return nil, fmt.Errorf("download: %w", err)
	}
	return data, nil
}

// Sets is the stickerbot.Sets port over the Bot API sticker methods.
type Sets struct {
	api *bot.Bot
	log *slog.Logger
}

var _ stickerbot.Sets = Sets{}

// NewSets wraps the client.
func NewSets(api *bot.Bot, log *slog.Logger) Sets { return Sets{api: api, log: log} }

const staticFormat = "static"

// Upload stores a sticker file for later use in a set.
func (s Sets) Upload(ctx context.Context, user int64, png []byte) (string, error) {
	start := time.Now()
	f, err := s.api.UploadStickerFile(ctx, &bot.UploadStickerFileParams{
		UserID:        user,
		Sticker:       &models.InputFileUpload{Filename: "sticker.png", Data: bytes.NewReader(png)},
		StickerFormat: staticFormat,
	})
	tg.TraceAPI(ctx, s.log, "uploadStickerFile", start)
	if err != nil {
		return "", stickerErr("uploadStickerFile", err)
	}
	return f.FileID, nil
}

// customEmojiType is the Bot API sticker type of a custom-emoji set.
const customEmojiType = "custom_emoji"

// Create makes a set. Stickers given as PNG are attached to the request, each
// under its own part name.
func (s Sets) Create(ctx context.Context, set stickerbot.NewSet) error {
	params := &bot.CreateNewStickerSetParams{UserID: set.User, Name: set.Name, Title: set.Title}
	if set.Kind == stickerbot.KindMosaic {
		params.StickerType = customEmojiType
	}
	for i, st := range set.Stickers {
		params.Stickers = append(params.Stickers, inputSticker(st, "tile"+strconv.Itoa(i)))
	}
	start := time.Now()
	_, err := s.api.CreateNewStickerSet(ctx, params)
	tg.TraceAPI(ctx, s.log, "createNewStickerSet", start)
	return stickerErr("createNewStickerSet", err)
}

func inputSticker(st stickerbot.InputSticker, part string) models.InputSticker {
	in := models.InputSticker{Sticker: st.FileID, Format: staticFormat, EmojiList: st.Emoji}
	if st.FileID == "" {
		in.Sticker = "attach://" + part
		in.StickerAttachment = bytes.NewReader(st.PNG)
	}
	return in
}

// Add appends an uploaded sticker to a set.
func (s Sets) Add(ctx context.Context, user int64, name string, st stickerbot.InputSticker) error {
	if st.FileID == "" {
		return errors.New("add sticker: upload the file first")
	}
	start := time.Now()
	_, err := s.api.AddStickerToSet(ctx, &bot.AddStickerToSetParams{
		UserID: user, Name: name, Sticker: inputSticker(st, ""),
	})
	tg.TraceAPI(ctx, s.log, "addStickerToSet", start)
	return stickerErr("addStickerToSet", err)
}

// Get reads a set.
func (s Sets) Get(ctx context.Context, name string) (stickerbot.Set, error) {
	start := time.Now()
	set, err := s.api.GetStickerSet(ctx, &bot.GetStickerSetParams{Name: name})
	tg.TraceAPI(ctx, s.log, "getStickerSet", start)
	if err != nil {
		return stickerbot.Set{}, stickerErr("getStickerSet", err)
	}
	out := stickerbot.Set{Title: set.Title, Kind: stickerbot.KindStickers, Stickers: make([]stickerbot.SetSticker, len(set.Stickers))}
	if set.StickerType == customEmojiType {
		out.Kind = stickerbot.KindMosaic
	}
	for i, st := range set.Stickers {
		out.Stickers[i] = stickerbot.SetSticker{FileID: st.FileID, UniqueID: st.FileUniqueID, CustomEmojiID: st.CustomEmojiID}
	}
	return out, nil
}

// DeleteSticker removes a sticker from its set.
func (s Sets) DeleteSticker(ctx context.Context, fileID string) error {
	start := time.Now()
	_, err := s.api.DeleteStickerFromSet(ctx, &bot.DeleteStickerFromSetParams{Sticker: fileID})
	tg.TraceAPI(ctx, s.log, "deleteStickerFromSet", start)
	err = stickerErr("deleteStickerFromSet", err)
	if errors.Is(err, stickerbot.ErrUnsupportedImage) {
		// "wrong file identifier": the sticker is no longer there, not a bad image.
		return fmt.Errorf("deleteStickerFromSet: %w", stickerbot.ErrStickerGone)
	}
	return err
}

// DeleteSet deletes a set the bot created.
func (s Sets) DeleteSet(ctx context.Context, name string) error {
	start := time.Now()
	_, err := s.api.DeleteStickerSet(ctx, &bot.DeleteStickerSetParams{Name: name})
	tg.TraceAPI(ctx, s.log, "deleteStickerSet", start)
	return stickerErr("deleteStickerSet", err)
}

// SetTitle renames a set.
func (s Sets) SetTitle(ctx context.Context, name, title string) error {
	start := time.Now()
	_, err := s.api.SetStickerSetTitle(ctx, &bot.SetStickerSetTitleParams{Name: name, Title: title})
	tg.TraceAPI(ctx, s.log, "setStickerSetTitle", start)
	return stickerErr("setStickerSetTitle", err)
}

// SetStickerCover uploads the cover of a sticker set. Without a file the field
// is left out of the request, which is how the Bot API drops a cover.
func (s Sets) SetStickerCover(ctx context.Context, user int64, name string, png []byte) error {
	params := &bot.SetStickerSetThumbnailParams{Name: name, UserID: user, Format: staticFormat}
	if png != nil {
		params.Thumbnail = &models.InputFileUpload{Filename: "cover.png", Data: bytes.NewReader(png)}
	}
	start := time.Now()
	_, err := s.api.SetStickerSetThumbnail(ctx, params)
	tg.TraceAPI(ctx, s.log, "setStickerSetThumbnail", start)
	return stickerErr("setStickerSetThumbnail", err)
}

// SetEmojiCover makes an emoji of a custom-emoji set its cover; an empty id is
// left out of the request, which drops the cover.
func (s Sets) SetEmojiCover(ctx context.Context, name, emojiID string) error {
	start := time.Now()
	_, err := s.api.SetCustomEmojiStickerSetThumbnail(ctx, &bot.SetCustomEmojiStickerSetThumbnailParams{
		Name: name, CustomEmojiID: emojiID,
	})
	tg.TraceAPI(ctx, s.log, "setCustomEmojiStickerSetThumbnail", start)
	return stickerErr("setCustomEmojiStickerSetThumbnail", err)
}

// Payments is the stickerbot.Payments port over the Bot API Stars methods.
type Payments struct {
	api   *bot.Bot
	log   *slog.Logger
	stars tg.Stars
}

var _ stickerbot.Payments = Payments{}

// NewPayments wraps the client.
func NewPayments(api *bot.Bot, log *slog.Logger) Payments {
	return Payments{api: api, log: log, stars: tg.NewStars(api, log)}
}

// Refund returns a Stars payment.
func (p Payments) Refund(ctx context.Context, user int64, chargeID string) error {
	err := p.stars.Refund(ctx, user, chargeID)
	if err != nil && mentions(err, "CHARGE_ALREADY_REFUNDED") {
		return fmt.Errorf("refundStarPayment: %w", stickerbot.ErrAlreadyRefunded)
	}
	if limited := rateLimited(err); limited != nil {
		return fmt.Errorf("refundStarPayment: %w", limited)
	}
	return err
}

// rateLimited is the domain's error for Telegram's 429, nil for any other.
func rateLimited(err error) error {
	var rl *bot.TooManyRequestsError
	if !errors.As(err, &rl) {
		return nil
	}
	return &stickerbot.RateLimitedError{RetryAfter: time.Duration(rl.RetryAfter) * time.Second}
}

// stickerErr translates the Bot API's answers on sticker methods into domain
// errors. The Bot API has no codes for them, only description texts.
func stickerErr(op string, err error) error {
	if err == nil {
		return nil
	}
	if limited := rateLimited(err); limited != nil {
		return limited
	}
	var domain error
	switch {
	case mentions(err, "STICKERSET_INVALID", "sticker set not found"):
		domain = stickerbot.ErrSetGone
	case mentions(err, "STICKERS_TOO_MUCH", "too many stickers"):
		domain = stickerbot.ErrSetFull
	case mentions(err, "already occupied", "SHORTNAME_OCCUPY_FAILED"):
		domain = stickerbot.ErrNameTaken
	case mentions(err, "STICKER_EMOJI_INVALID", "invalid sticker emojis", "emoji_list"):
		domain = stickerbot.ErrBadEmoji
	case mentions(err, "STICKER_INVALID", "sticker not found"):
		domain = stickerbot.ErrStickerGone
	case mentions(err, "STICKER_PNG", "STICKER_FILE_INVALID", "IMAGE_PROCESS_FAILED", "wrong file"):
		domain = stickerbot.ErrUnsupportedImage
	case tg.IsRefusal(err): // a 4xx: Telegram read the request and changed nothing
		return fmt.Errorf("%w: %w", tg.APIError(op, err), stickerbot.ErrRejected)
	default:
		// A 5xx, a transport or a context error: Telegram may have acted. The
		// SDK quotes an answer it cannot decode, and that has pack titles.
		return tg.PrivateAPIError(op, err)
	}
	return fmt.Errorf("%s: %w", op, domain)
}

func mentions(err error, texts ...string) bool {
	msg := strings.ToLower(err.Error())
	for _, t := range texts {
		if strings.Contains(msg, strings.ToLower(t)) {
			return true
		}
	}
	return false
}
