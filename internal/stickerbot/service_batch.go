package stickerbot

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/alexe0110/most-app/internal/platform/admission"
)

const (
	// batchReserve is how much time must be left to start another image, so
	// that its add is not cut off with an unknown outcome. The longest waits
	// with a bound of their own come before the add: 3 s for a media slot and
	// 30 s for the download. The other 12 s are for the render, the upload and
	// three short calls on the set.
	batchReserve = 45 * time.Second
	// batchBusyWait is the pause before another try for a busy media slot. A
	// refused try costs the user an admission credit all the same, so it is the
	// time in which admission gives one back (a copy, it exports no such
	// constant): waiting takes nothing from the user's next images.
	batchBusyWait = 5 * time.Second
	// batchBusyTries bounds the tries after the first one. With the slot's own
	// queue of 3 s, one image waits for at most half a minute.
	batchBusyTries = 3
	// batchMaxFailures failures in a row end a batch: the next image would
	// most likely fail too.
	batchMaxFailures = 2
	// batchLine is a user's batches at once: one running, one waiting for it.
	batchLine = 2
	// batchReadyWait bounds asking the database whether it is alive.
	batchReadyWait = 3 * time.Second
)

// Batch is images to add with the same emoji, in order.
type Batch struct {
	Files []string
	Emoji []string
}

// Outcome is what became of one image of a batch.
type Outcome int

// Outcomes of an image. Only BatchAdded is a sticker the user surely has; only
// BatchFailed and BatchNotStarted are images they surely do not.
const (
	BatchNotStarted Outcome = iota
	BatchAdded
	BatchFailed
	BatchUncertain
)

// BatchItem is the result for one image.
type BatchItem struct {
	Outcome Outcome
	Err     error // why it failed or is uncertain
}

// Retry reports whether the image may be added by another try: it surely was
// not added, and the file itself is not the reason.
func (i BatchItem) Retry() bool {
	return i.Outcome == BatchNotStarted || (i.Outcome == BatchFailed && !badFile(i.Err))
}

// BatchPack is a pack that got stickers of a batch.
type BatchPack struct {
	Pack  Pack // as it was at the end of the batch
	Added int
	New   bool // the batch started it
	Gone  bool // deleted before the end of the batch: its link is dead
}

// BatchResult is what became of a batch.
type BatchResult struct {
	Items []BatchItem // one per file, in order
	Packs []BatchPack // in the order they were touched
	// Halt is why the batch ended early, nil if every image had its turn: one
	// of the ErrBatch errors, the end of ctx, or the error of the image it ended at.
	Halt error
}

// Count is how many images had the outcome.
func (r BatchResult) Count(o Outcome) int {
	n := 0
	for _, i := range r.Items {
		if i.Outcome == o {
			n++
		}
	}
	return n
}

// AddBatch adds images strictly one after another, each as AddSticker does: it
// takes the media slot and the user's lock for itself only, so other users and
// the user's own /packs get their turn in between, and it goes to the pack that
// is current by then. No bytes are kept from one image to the next.
//
// Another image starts only until next is done and while batchReserve is left of
// ctx; the image being added is finished either way. progress hears the number,
// from 1, of each image about to start, and must not block. A user has one batch
// at a time: a second one waits here, a third is ErrBatchQueue.
//
// An uncertain image ends the batch: a late add of its could be taken for the
// next image's, and a late set would become a second pack.
func (s *Service) AddBatch(ctx, next context.Context, u User, b Batch, progress func(n int)) (res BatchResult) {
	res = BatchResult{Items: make([]BatchItem, len(b.Files))}
	starts, cancel := batchWindow(ctx, next)
	defer cancel()
	leave, err := s.batches.lockLine(starts, u.ID, batchLine)
	if err != nil {
		if !errors.Is(err, ErrBatchQueue) {
			err = batchEnd(ctx, next)
		}
		res.Halt = err
		return res
	}
	defer leave()
	defer func() { s.rereadPacks(ctx, u, res.Packs) }()

	failures := 0
	for i, file := range b.Files {
		if ctx.Err() != nil || starts.Err() != nil {
			res.Halt = batchEnd(ctx, next)
			return res
		}
		progress(i + 1)
		added, err := s.addPatiently(ctx, starts, u, file, b.Emoji)
		if err == nil {
			res.Items[i].Outcome = BatchAdded
			res.count(added)
			failures = 0
			continue
		}
		if res.Items[i], res.Halt = s.judge(ctx, next, err); res.Halt != nil {
			return res
		}
		if badFile(err) {
			failures = 0
			continue
		}
		if failures++; failures == batchMaxFailures {
			res.Halt = ErrBatchBroken
			return res
		}
	}
	return res
}

// batchWindow is done once no other image of a batch may start.
func batchWindow(ctx, next context.Context) (context.Context, context.CancelFunc) {
	var starts context.Context
	var cancel context.CancelFunc
	if deadline, ok := ctx.Deadline(); ok {
		starts, cancel = context.WithDeadline(next, deadline.Add(-batchReserve))
	} else {
		starts, cancel = context.WithCancel(next)
	}
	unlink := context.AfterFunc(ctx, cancel)
	return starts, func() {
		unlink()
		cancel()
	}
}

// batchEnd is why no other image may start.
func batchEnd(ctx, next context.Context) error {
	switch {
	case errors.Is(ctx.Err(), context.Canceled):
		return fmt.Errorf("add batch: %w", ctx.Err())
	case ctx.Err() == nil && next.Err() != nil:
		return ErrBatchStopped
	}
	return ErrBatchTime
}

// addPatiently is AddSticker that waits out a busy bot, and once the pause
// Telegram asks for, if another try may start after that. Both refusals mean
// that nothing was added.
func (s *Service) addPatiently(ctx, starts context.Context, u User, file string, emoji []string) (Added, error) {
	busy, limited := 0, false
	for {
		added, err := s.AddSticker(ctx, u, Picture{FileID: file}, emoji)
		var rl *RateLimitedError
		var wait time.Duration
		switch {
		case err == nil || uncertain(err):
			return added, err
		case (errors.Is(err, admission.ErrBusy) || errors.Is(err, admission.ErrUserBusy)) && busy < batchBusyTries:
			busy++
			wait = batchBusyWait
		case errors.As(err, &rl) && !limited:
			limited = true
			wait = max(rl.RetryAfter, time.Second)
		default:
			return added, err
		}
		if !pause(starts, wait) {
			return added, err
		}
	}
}

// pause waits for d and reports whether ctx is still good then. A wait that ctx
// is known to cut short does not begin.
func pause(ctx context.Context, d time.Duration) bool {
	if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) <= d {
		return false
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return ctx.Err() == nil
	}
}

// judge tells the outcome of an image that was not added and, if the batch must
// end at it, why.
func (s *Service) judge(ctx, next context.Context, err error) (BatchItem, error) {
	var rl *RateLimitedError
	switch {
	case uncertain(err):
		return BatchItem{BatchUncertain, err}, err
	case badFile(err):
		return BatchItem{BatchFailed, err}, nil
	case errors.Is(err, ErrBadEmoji):
		return BatchItem{}, err
	case admission.Rejected(err) || errors.As(err, &rl):
		// It did not get its turn, and neither would the next one.
		if ctx.Err() != nil || next.Err() != nil {
			err = batchEnd(ctx, next)
		}
		return BatchItem{}, err
	case ctx.Err() != nil:
		return BatchItem{BatchFailed, err}, batchEnd(ctx, next)
	case errors.Is(err, ErrOrphanSet):
		return BatchItem{BatchFailed, err}, ErrBatchBroken
	}
	ctx, cancel := context.WithTimeout(ctx, batchReadyWait)
	defer cancel()
	if dbErr := s.repo.Ready(ctx); dbErr != nil {
		return BatchItem{BatchFailed, err}, fmt.Errorf("%w: %w", ErrBatchBroken, dbErr)
	}
	return BatchItem{BatchFailed, err}, nil
}

// uncertain reports an add that may have happened or may still happen.
func uncertain(err error) bool {
	return errors.Is(err, ErrUnconfirmed) || errors.Is(err, ErrSetUnconfirmed)
}

// badFile reports an image that no retry will turn into a sticker.
func badFile(err error) bool {
	return errors.Is(err, ErrUnsupportedImage) || errors.Is(err, ErrImageTooLarge) || errors.Is(err, ErrFileTooLarge)
}

// rereadPacks brings the packs of a batch up to date: between the images and
// after them the user, or the bot itself, may have renamed or deleted one. A
// pack that cannot be read stays as its last image left it.
func (s *Service) rereadPacks(ctx context.Context, u User, packs []BatchPack) {
	ctx, cancel := settleCtx(ctx)
	defer cancel()
	for i := range packs {
		p, err := s.repo.Pack(ctx, u.ID, packs[i].Pack.ID)
		switch {
		case errors.Is(err, ErrNotFound):
			packs[i].Gone = true
		case err != nil:
			s.log.WarnContext(ctx, "read pack after batch", "err", err)
		default:
			packs[i].Pack = p
		}
	}
}

func (r *BatchResult) count(a Added) {
	i := slices.IndexFunc(r.Packs, func(p BatchPack) bool { return p.Pack.ID == a.Pack.ID })
	if i < 0 {
		i = len(r.Packs)
		r.Packs = append(r.Packs, BatchPack{New: a.NewPack})
	}
	r.Packs[i].Pack = a.Pack
	r.Packs[i].Added++
}
