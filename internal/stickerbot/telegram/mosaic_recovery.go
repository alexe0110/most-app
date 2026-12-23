package telegram

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/go-telegram/bot"

	"github.com/alexe0110/most-app/internal/platform/tg"
	"github.com/alexe0110/most-app/internal/stickerbot"
)

// recoveryTimeout bounds what one attempt may wait for: the user's operation in
// progress and Telegram's answer about the set.
const recoveryTimeout = 30 * time.Second

// MosaicRecovery settles the mosaics whose outcome no request learned and tells
// their users. It needs no single runner: whichever process settles an attempt
// tells the user, the others find it settled.
type MosaicRecovery struct {
	out tg.Sender
	svc *stickerbot.Service
	log *slog.Logger
}

// NewMosaicRecovery builds the recovery over the bot's client.
func NewMosaicRecovery(api *bot.Bot, svc *stickerbot.Service, log *slog.Logger) MosaicRecovery {
	return MosaicRecovery{out: tg.NewSender(api, log), svc: svc, log: log}
}

// Watch makes a pass at once and then on schedule s until ctx is done.
func (r MosaicRecovery) Watch(ctx context.Context, s Schedule) {
	s.run(ctx, r.log, "mosaic recovery failed", 0, r.Pass)
}

// Pass settles the abandoned attempts and deletes the events past their
// retention. An attempt that cannot be settled now is logged and left for the
// next pass; a 429 leaves the rest too. The pass goes through all the attempts,
// a batch at a time, so those that never settle do not hold up the newer ones.
func (r MosaicRecovery) Pass(ctx context.Context) error {
	var last stickerbot.StaleUse
	for {
		listCtx, cancel := context.WithTimeout(ctx, ledgerCallTimeout)
		uses, err := r.svc.StaleMosaics(listCtx, last)
		cancel()
		if err != nil {
			return err
		}
		for _, use := range uses {
			err := r.settle(ctx, use)
			var limited *stickerbot.RateLimitedError
			switch {
			case ctx.Err() != nil:
				return ctx.Err()
			case errors.As(err, &limited):
				r.log.WarnContext(ctx, "mosaic recovery stopped by a rate limit", "retry_after", limited.RetryAfter)
				return r.purge(ctx)
			case err != nil:
				r.log.WarnContext(ctx, "recover mosaic", "err", err, "use_id", use.ID, "user_id", use.User.ID, "set", use.Set)
			}
		}
		if len(uses) < stickerbot.RecoveryBatch {
			return r.purge(ctx)
		}
		last = uses[len(uses)-1]
	}
}

// settle settles one attempt and tells its user, unless someone else did.
func (r MosaicRecovery) settle(ctx context.Context, use stickerbot.StaleUse) error {
	callCtx, cancel := context.WithTimeout(ctx, recoveryTimeout)
	defer cancel()
	res, err := r.svc.RecoverMosaic(callCtx, use)
	if err != nil || !res.Settled {
		return err
	}
	r.log.InfoContext(ctx, "mosaic recovered", "use_id", use.ID, "user_id", use.User.ID, "made", res.Pack != nil)
	r.notify(ctx, use, res)
	return nil
}

// notify tells the user how their mosaic ended, at most once: the attempt is
// settled, so no later pass finds it. The message goes out even if the process
// is stopping.
func (r MosaicRecovery) notify(ctx context.Context, use stickerbot.StaleUse, res stickerbot.Recovery) {
	ctx, cancel := replyCtx(ctx)
	defer cancel()
	text, opts := fmt.Sprintf(textMosaicNotMade, use.Grid), []tg.MsgOpt(nil)
	if res.Pack != nil {
		text = fmt.Sprintf(textMosaicRecovered, use.Grid)
		opts = append(opts, tg.WithKeyboard(openKeyboard(*res.Pack)))
	}
	_, err := r.out.TrySend(ctx, use.User.TgID, text, opts...)
	r.out.LogFailure(ctx, slog.LevelWarn, "notify recovered mosaic", err, "use_id", use.ID, "user_id", use.User.ID)
}

func (r MosaicRecovery) purge(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, ledgerCallTimeout)
	defer cancel()
	return r.svc.PurgeEvents(ctx)
}
