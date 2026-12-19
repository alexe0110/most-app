package tg

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

const getMeWait = 10 * time.Second

// VerifyUsername asks Telegram which bot the token belongs to (getMe) and
// returns its username, without the @. A configured username that names
// another bot is an error: a typo or a swapped token would otherwise start a
// bot that looks alive but links to and names sticker sets after the wrong one.
// An empty configured username takes the actual one.
func (b *Bot) VerifyUsername(ctx context.Context, configured string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, getMeWait)
	defer cancel()
	start := time.Now()
	me, err := b.api.GetMe(ctx)
	TraceAPI(ctx, b.log, "getMe", start)
	if err != nil {
		return "", PrivateAPIError("get me", err)
	}
	return matchUsername(configured, me.Username)
}

// matchUsername compares the configured username with the actual one the way
// Telegram does: case-insensitive, an optional leading @.
func matchUsername(configured, actual string) (string, error) {
	if actual == "" {
		return "", errors.New("get me: the bot has no username")
	}
	want := strings.TrimPrefix(configured, "@")
	if want != "" && !strings.EqualFold(want, actual) {
		return "", fmt.Errorf("TELEGRAM_BOT_USERNAME is %q, but the token belongs to @%s", configured, actual)
	}
	return actual, nil
}
