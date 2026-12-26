package toolsbot

import (
	"context"
	"errors"
	"fmt"

	"github.com/alexe0110/most-app/internal/platform/admission"
	"github.com/alexe0110/most-app/internal/platform/convert"
)

// Ports are what the service needs from outside.
type Ports struct {
	Files     Files
	Converter Converter
	// Media is the budget of heavy work, one for the whole process.
	Media *admission.Budget
}

// Service runs file operations.
type Service struct {
	files Files
	conv  Converter
	media *admission.Budget
	ops   Operations
}

// NewService builds the service; only ops are allowed.
func NewService(p Ports, ops Operations) *Service {
	return &Service{files: p.Files, conv: p.Converter, media: p.Media, ops: ops}
}

// Operations are the allowed operations.
func (s *Service) Operations() Operations { return s.ops }

// Job is one operation on files the user has sent.
type Job struct {
	// User keeps one user from taking the whole budget. The bot has no accounts,
	// so it is the Telegram id; it is never logged.
	User      string
	Operation Operation
	Files     []string       // Telegram file ids; for a PDF in the order of the pages
	MaxBytes  int            // the size to compress to
	Format    convert.Format // to compress in
	Degrees   int            // to rotate by, clockwise
	Pages     PageSelection
}

// PageSelection is pages of a PDF, as the user typed them ("1-3, 5"), to be kept or to
// be removed.
type PageSelection struct {
	Range string
	Keep  bool
}

// cost of a job in the media budget. Cleaning makes a copy and reads it back.
func (j Job) cost() int {
	if len(j.Files) > 1 || j.Operation == OpFileClean {
		return admission.Batch
	}
	return admission.Single
}

// Result is a finished file or what was found in the user's one. It holds the media
// slot, because its bytes are still in memory: call Release as soon as it is sent.
type Result struct {
	File
	Found   Found            // OpFileInfo and OpFileClean: what the user's file carries
	Left    convert.FileInfo // OpFileClean: what the check read in the copy
	InBytes int              // all sources together, as downloaded; known after a failure too
	Missed  bool             // compressing: the size asked for is out of reach, this is the closest
	release func()
}

// Release drops the bytes and frees the media slot. It is safe to repeat and on a
// failed result.
func (r *Result) Release() {
	r.Data = nil
	if r.release != nil {
		r.release()
	}
}

// Run does the job. The slot is taken before the first download; after an error
// it is free again, so the caller may talk to the user at leisure. An operation
// whose ctx was canceled ends with ErrCanceled, whatever step noticed it.
func (s *Service) Run(ctx context.Context, job Job) (Result, error) {
	if !s.ops.Has(job.Operation) {
		return Result{}, ErrNotAllowed
	}
	if least, most := job.Operation.files(); len(job.Files) < least || (most > 0 && len(job.Files) > most) {
		return Result{}, ErrBadInput
	}
	return s.admitted(ctx, job, s.process)
}

// PageCount tells how many pages a PDF has, so that the user can choose from them. It
// is the first step of OpPDFPages and takes a slot of its own, which is free again when
// it returns: the user may take minutes to answer.
func (s *Service) PageCount(ctx context.Context, user, fileID string) (int, error) {
	if !s.ops.Has(OpPDFPages) {
		return 0, ErrNotAllowed
	}
	job := Job{User: user, Operation: OpPDFPages, Files: []string{fileID}}
	res, err := s.admitted(ctx, job, func(ctx context.Context, job Job) (res Result, err error) {
		sources, err := s.files.Download(ctx, job.Files)
		if err == nil {
			res.Pages, err = s.conv.PageCount(ctx, sources[0])
		}
		return res, err
	})
	res.Release()
	return res.Pages, err
}

// admitted does the work of a job in a media slot and hands the slot over with the
// result.
func (s *Service) admitted(ctx context.Context, job Job, work func(context.Context, Job) (Result, error)) (Result, error) {
	slot, release, err := s.media.Acquire(ctx, job.User, job.cost())
	if err != nil {
		return Result{}, stopped(ctx, err)
	}
	handedOver := false
	defer func() { // a panic too: the handler recovers it and the process lives on
		if !handedOver {
			release()
		}
	}()
	res, err := work(slot, job)
	if err == nil {
		err = ctx.Err() // canceled at the last moment: nothing is to be sent
	}
	if err != nil {
		return Result{InBytes: res.InBytes}, stopped(ctx, err)
	}
	res.release, handedOver = release, true
	return res, nil
}

func (s *Service) process(ctx context.Context, job Job) (Result, error) {
	sources, err := s.files.Download(ctx, job.Files)
	var res Result
	for _, data := range sources {
		res.InBytes += len(data)
	}
	if err != nil {
		return res, err
	}
	err = s.produce(ctx, job, sources, &res)
	return res, err
}

// produce fills res with what the operation makes of the sources.
func (s *Service) produce(ctx context.Context, job Job, sources [][]byte, res *Result) (err error) {
	switch job.Operation {
	case OpPhotoPDF:
		res.File, err = s.conv.PhotosToPDF(ctx, sources)
	case OpCompress:
		res.File, err = s.conv.Compress(ctx, sources[0], job.MaxBytes, job.Format)
		res.Missed = len(res.Data) > job.MaxBytes
	case OpWebPJPG:
		res.File, err = s.conv.ToJPG(ctx, sources[0])
	case OpPDFRotate:
		res.File, err = s.conv.Rotate(ctx, sources[0], job.Degrees)
	case OpPDFPages:
		res.File, err = s.conv.SelectPages(ctx, sources[0], job.Pages)
	case OpPDFMerge:
		res.File, err = s.conv.Merge(ctx, sources)
	case OpFileInfo:
		res.Found, err = s.conv.Inspect(ctx, sources[0])
	case OpFileClean:
		var copied Cleaned
		copied, err = s.conv.Clean(ctx, sources[0])
		res.File, res.Found.FileInfo, res.Left = copied.File, copied.Before, copied.After
	default:
		err = ErrNotAllowed
	}
	return err
}

// stopped tells a step that failed because ctx ended from one that failed itself.
func stopped(ctx context.Context, err error) error {
	switch cause := ctx.Err(); {
	case cause == nil:
		return err
	case errors.Is(cause, context.Canceled):
		return fmt.Errorf("%w: %w", ErrCanceled, err)
	default:
		return fmt.Errorf("%w: %w", ErrTimeout, err)
	}
}
