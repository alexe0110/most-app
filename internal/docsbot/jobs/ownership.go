package jobs

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/riverqueue/river"

	"github.com/alexe0110/most-app/internal/docsbot"
)

type cloudLocker interface {
	LockCloudWork(context.Context, docsbot.UserID, docsbot.DocumentID) (context.Context, func(), error)
}

func acquireCloudWork(ctx context.Context, svc cloudLocker, log *slog.Logger, user docsbot.UserID, id docsbot.DocumentID) (context.Context, func(), error) {
	workCtx, release, err := svc.LockCloudWork(ctx, user, id)
	if errors.Is(err, docsbot.ErrCloudBusy) {
		log.DebugContext(ctx, "cloud operation busy", "user_id", user, "doc_id", id)
		err = river.JobSnooze(5 * time.Second)
	}
	return workCtx, release, err
}
