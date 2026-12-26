package toolsbot

import (
	"context"
	"errors"
	"fmt"

	"github.com/alexe0110/most-app/internal/platform/admission"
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
	Files     []string // Telegram file ids; for a PDF in the order of the pages
	MaxBytes  int      // the size to compress to
}

// cost of a job in the media budget.
func (j Job) cost() int {
	if len(j.Files) > 1 {
		return admission.Batch
	}
	return admission.Single
}

// Result is a finished file. It holds the media slot, because its bytes are still
// in memory: call Release as soon as the file is sent.
type Result struct {
	File
	InBytes int  // all sources together, as downloaded; known after a failure too
	Missed  bool // compressing: the size asked for is out of reach, this is the closest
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
	if len(job.Files) == 0 || (len(job.Files) > 1 && job.Operation != OpPhotoPDF) {
		return Result{}, ErrBadInput
	}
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
	res, err := s.process(slot, job)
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
	switch job.Operation {
	case OpPhotoPDF:
		res.File, err = s.conv.PhotosToPDF(ctx, sources)
	case OpCompress:
		res.File, err = s.conv.Compress(ctx, sources[0], job.MaxBytes)
		res.Missed = len(res.Data) > job.MaxBytes
	case OpWebPJPG:
		res.File, err = s.conv.ToJPG(ctx, sources[0])
	default:
		err = ErrNotAllowed
	}
	return res, err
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
