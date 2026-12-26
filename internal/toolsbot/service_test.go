package toolsbot_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/admission"
	"github.com/alexe0110/most-app/internal/platform/convert"
	"github.com/alexe0110/most-app/internal/toolsbot"
)

// ports downloads a file as its own id and "converts" by naming the operation.
type ports struct {
	t           *testing.T
	media       *admission.Budget
	downloadErr error // after the first file
	convertErr  error
	during      func() // runs in the conversion
	downloads   int
}

func (p *ports) Download(ctx context.Context, ids []string) ([][]byte, error) {
	require.True(p.t, admission.Held(ctx), "the slot is taken before the download")
	p.downloads++
	var out [][]byte
	for i, id := range ids {
		if i == 1 && p.downloadErr != nil {
			return out, p.downloadErr
		}
		out = append(out, []byte(id))
	}
	return out, nil
}

func (p *ports) made(ctx context.Context, name string, pages int) (toolsbot.File, error) {
	require.True(p.t, admission.Held(ctx))
	if p.during != nil {
		p.during()
	}
	return toolsbot.File{Data: []byte(name), Pages: pages}, p.convertErr
}

func (p *ports) PhotosToPDF(ctx context.Context, images [][]byte) (toolsbot.File, error) {
	var names []string
	for _, img := range images {
		names = append(names, string(img))
	}
	return p.made(ctx, "pdf:"+strings.Join(names, "+"), len(images))
}

func (p *ports) Compress(ctx context.Context, image []byte, _ int, format convert.Format) (toolsbot.File, error) {
	return p.made(ctx, string(format)+":"+string(image), 0)
}

func (p *ports) ToJPG(ctx context.Context, image []byte) (toolsbot.File, error) {
	return p.made(ctx, "jpg:"+string(image), 0)
}

func (p *ports) PageCount(ctx context.Context, pdf []byte) (int, error) {
	f, err := p.made(ctx, "", len(pdf))
	return f.Pages, err
}

func (p *ports) Rotate(ctx context.Context, pdf []byte, degrees int) (toolsbot.File, error) {
	return p.made(ctx, fmt.Sprintf("turned %d:%s", degrees, pdf), 0)
}

func (p *ports) SelectPages(ctx context.Context, pdf []byte, pages toolsbot.PageSelection) (toolsbot.File, error) {
	return p.made(ctx, fmt.Sprintf("%s keep=%t:%s", pages.Range, pages.Keep, pdf), 0)
}

func (p *ports) Merge(ctx context.Context, pdfs [][]byte) (toolsbot.File, error) {
	return p.made(ctx, "merged:"+string(bytes.Join(pdfs, []byte("+"))), 0)
}

func (p *ports) Inspect(ctx context.Context, data []byte) (toolsbot.Found, error) {
	_, err := p.made(ctx, "", 0)
	return toolsbot.Found{FileInfo: convert.FileInfo{Size: len(data)}, Refusal: toolsbot.ErrSigned}, err
}

func (p *ports) Clean(ctx context.Context, data []byte) (toolsbot.Cleaned, error) {
	f, err := p.made(ctx, "clean:"+string(data), 0)
	return toolsbot.Cleaned{File: f, Before: convert.FileInfo{Size: 2}, After: convert.FileInfo{Size: 1}}, err
}

func TestService_Run(t *testing.T) {
	const runTime = time.Minute
	broken := errors.New("broken")
	all := toolsbot.Operations{toolsbot.OpPhotoPDF, toolsbot.OpCompress, toolsbot.OpWebPJPG}
	pdfs := toolsbot.Operations{toolsbot.OpPDFRotate, toolsbot.OpPDFPages, toolsbot.OpPDFMerge}
	tests := []struct {
		name     string
		ops      toolsbot.Operations
		job      toolsbot.Job
		setup    func(p *ports, cancel context.CancelFunc)
		want     string // the bytes of the result
		pages    int
		in       int
		missed   bool
		wantErr  error
		untapped bool // nothing is downloaded
	}{
		{name: "photos in the order given", ops: all, job: toolsbot.Job{Operation: toolsbot.OpPhotoPDF, Files: []string{"b", "a"}}, want: "pdf:b+a", pages: 2, in: 2},
		{name: "to JPG", ops: all, job: toolsbot.Job{Operation: toolsbot.OpWebPJPG, Files: []string{"a"}}, want: "jpg:a", in: 1},
		{name: "compressed", ops: all, job: toolsbot.Job{Operation: toolsbot.OpCompress, Files: []string{"a"}, MaxBytes: 6, Format: convert.JPEG}, want: "jpeg:a", in: 1},
		{name: "compressed in PNG", ops: all, job: toolsbot.Job{Operation: toolsbot.OpCompress, Files: []string{"a"}, MaxBytes: 6, Format: convert.PNG}, want: "png:a", in: 1},
		{name: "the size is out of reach", ops: all, job: toolsbot.Job{Operation: toolsbot.OpCompress, Files: []string{"a"}, MaxBytes: 5, Format: convert.JPEG}, want: "jpeg:a", in: 1, missed: true},
		{name: "rotated", ops: pdfs, job: toolsbot.Job{Operation: toolsbot.OpPDFRotate, Files: []string{"a"}, Degrees: 90}, want: "turned 90:a", in: 1},
		{name: "pages kept", ops: pdfs, job: toolsbot.Job{Operation: toolsbot.OpPDFPages, Files: []string{"a"}, Pages: toolsbot.PageSelection{Range: "1-2", Keep: true}},
			want: "1-2 keep=true:a", in: 1},
		{name: "merged in the order given", ops: pdfs, job: toolsbot.Job{Operation: toolsbot.OpPDFMerge, Files: []string{"b", "a"}}, want: "merged:b+a", in: 2},
		{name: "one file to merge", ops: pdfs, job: toolsbot.Job{Operation: toolsbot.OpPDFMerge, Files: []string{"a"}}, wantErr: toolsbot.ErrBadInput, untapped: true},
		{name: "several files to rotate", ops: pdfs, job: toolsbot.Job{Operation: toolsbot.OpPDFRotate, Files: []string{"a", "b"}}, wantErr: toolsbot.ErrBadInput, untapped: true},
		{name: "PDFs are not allowed", ops: all, job: toolsbot.Job{Operation: toolsbot.OpPDFMerge, Files: []string{"a", "b"}}, wantErr: toolsbot.ErrNotAllowed, untapped: true},
		{name: "not allowed", ops: all[:1], job: toolsbot.Job{Operation: toolsbot.OpCompress, Files: []string{"a"}}, wantErr: toolsbot.ErrNotAllowed, untapped: true},
		{name: "everything is off", job: toolsbot.Job{Operation: toolsbot.OpPhotoPDF, Files: []string{"a"}}, wantErr: toolsbot.ErrNotAllowed, untapped: true},
		{name: "no files", ops: all, job: toolsbot.Job{Operation: toolsbot.OpPhotoPDF}, wantErr: toolsbot.ErrBadInput, untapped: true},
		{name: "several files for one", ops: all, job: toolsbot.Job{Operation: toolsbot.OpWebPJPG, Files: []string{"a", "b"}}, wantErr: toolsbot.ErrBadInput, untapped: true},
		{name: "a part is not downloaded", ops: all, job: toolsbot.Job{Operation: toolsbot.OpPhotoPDF, Files: []string{"a", "b"}},
			setup: func(p *ports, _ context.CancelFunc) { p.downloadErr = toolsbot.ErrDownload }, in: 1, wantErr: toolsbot.ErrDownload},
		{name: "the conversion fails", ops: all, job: toolsbot.Job{Operation: toolsbot.OpPhotoPDF, Files: []string{"a"}},
			setup: func(p *ports, _ context.CancelFunc) { p.convertErr = broken }, in: 1, wantErr: broken},
		{name: "canceled before", ops: all, job: toolsbot.Job{Operation: toolsbot.OpPhotoPDF, Files: []string{"a"}},
			setup: func(_ *ports, cancel context.CancelFunc) { cancel() }, wantErr: toolsbot.ErrCanceled, untapped: true},
		{name: "canceled during", ops: all, job: toolsbot.Job{Operation: toolsbot.OpPhotoPDF, Files: []string{"a"}},
			setup: func(p *ports, cancel context.CancelFunc) { p.during, p.convertErr = cancel, toolsbot.ErrTimeout }, in: 1, wantErr: toolsbot.ErrCanceled},
		{name: "canceled when it was ready", ops: all, job: toolsbot.Job{Operation: toolsbot.OpPhotoPDF, Files: []string{"a"}},
			setup: func(p *ports, cancel context.CancelFunc) { p.during = cancel }, in: 1, wantErr: toolsbot.ErrCanceled},
		{name: "out of time", ops: all, job: toolsbot.Job{Operation: toolsbot.OpPhotoPDF, Files: []string{"a"}},
			setup: func(p *ports, _ context.CancelFunc) {
				p.during, p.convertErr = func() { time.Sleep(2 * runTime) }, broken
			}, in: 1, wantErr: toolsbot.ErrTimeout},
		{name: "out of time when it was ready", ops: all, job: toolsbot.Job{Operation: toolsbot.OpPhotoPDF, Files: []string{"a"}},
			setup: func(p *ports, _ context.CancelFunc) { p.during = func() { time.Sleep(2 * runTime) } }, in: 1, wantErr: toolsbot.ErrTimeout},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), runTime)
				defer cancel()
				p := &ports{t: t, media: admission.New(1, nil, nil)}
				if tt.setup != nil {
					tt.setup(p, cancel)
				}
				tt.job.User = "u"

				res, err := toolsbot.NewService(toolsbot.Ports{Files: p, Converter: p, Media: p.media}, tt.ops).Run(ctx, tt.job)

				require.Equal(t, tt.untapped, p.downloads == 0)
				require.Equal(t, tt.in, res.InBytes)
				if tt.wantErr != nil {
					require.ErrorIs(t, err, tt.wantErr)
					require.Empty(t, res.Data)
				} else {
					require.NoError(t, err)
					require.Equal(t, tt.want, string(res.Data))
					require.Equal(t, tt.pages, res.Pages)
					require.Equal(t, tt.missed, res.Missed)
					_, _, err = p.media.Acquire(t.Context(), "u", admission.Single)
					require.ErrorIs(t, err, admission.ErrUserBusy, "the slot is held until the result is sent")
				}
				res.Release()
				res.Release()
				require.Empty(t, res.Data, "the bytes go with the slot")
				_, release, err := p.media.Acquire(t.Context(), "u", admission.Single)
				require.NoError(t, err, "the slot is free")
				release()
			})
		})
	}
}

// The handler recovers a panic and the process lives on: the slot must not stay
// taken.
func TestService_Run_panicFreesSlot(t *testing.T) {
	media := admission.New(1, nil, nil)
	p := &ports{t: t, media: media, during: func() { panic("boom") }}
	svc := toolsbot.NewService(toolsbot.Ports{Files: p, Converter: p, Media: media}, toolsbot.Operations{toolsbot.OpPhotoPDF})

	require.Panics(t, func() {
		_, _ = svc.Run(t.Context(), toolsbot.Job{User: "u", Operation: toolsbot.OpPhotoPDF, Files: []string{"a"}})
	})

	_, release, err := media.Acquire(t.Context(), "u", admission.Single)
	require.NoError(t, err)
	release()
}

func TestService_Run_metadata(t *testing.T) {
	p := &ports{t: t, media: admission.New(1, nil, nil)}
	svc := toolsbot.NewService(toolsbot.Ports{Files: p, Converter: p, Media: p.media}, toolsbot.Operations{toolsbot.OpFileInfo, toolsbot.OpFileClean})

	seen, err := svc.Run(t.Context(), toolsbot.Job{User: "u", Operation: toolsbot.OpFileInfo, Files: []string{"abc"}})
	require.NoError(t, err)
	require.Equal(t, 3, seen.Found.Size)
	require.ErrorIs(t, seen.Found.Refusal, toolsbot.ErrSigned)
	require.Empty(t, seen.Data, "looking makes no file")
	seen.Release()

	cleaned, err := svc.Run(t.Context(), toolsbot.Job{User: "u", Operation: toolsbot.OpFileClean, Files: []string{"abc"}})
	require.NoError(t, err)
	require.Equal(t, "clean:abc", string(cleaned.Data))
	require.Equal(t, []int{2, 1}, []int{cleaned.Found.Size, cleaned.Left.Size}, "before and after")
	cleaned.Release()
}

func TestService_PageCount(t *testing.T) {
	broken := errors.New("broken")
	tests := []struct {
		name    string
		ops     toolsbot.Operations
		setup   func(p *ports)
		want    int
		wantErr error
	}{
		{name: "counted", ops: toolsbot.Operations{toolsbot.OpPDFPages}, want: 3},
		{name: "not allowed", ops: toolsbot.Operations{toolsbot.OpPDFRotate}, wantErr: toolsbot.ErrNotAllowed},
		{name: "a broken file", ops: toolsbot.Operations{toolsbot.OpPDFPages}, setup: func(p *ports) { p.convertErr = broken }, wantErr: broken},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := &ports{t: t, media: admission.New(1, nil, nil)}
			if tt.setup != nil {
				tt.setup(p)
			}
			n, err := toolsbot.NewService(toolsbot.Ports{Files: p, Converter: p, Media: p.media}, tt.ops).PageCount(t.Context(), "u", "abc")
			require.ErrorIs(t, err, tt.wantErr)
			require.Equal(t, tt.want, n)

			_, release, err := p.media.Acquire(t.Context(), "u", admission.Single)
			require.NoError(t, err, "nothing is held while the user thinks")
			release()
		})
	}
}

// Several files cost a batch, and so does cleaning, which reads its copy back.
func TestService_Run_cost(t *testing.T) {
	for name, tt := range map[string]struct {
		op    toolsbot.Operation
		files []string
		runs  int // until the budget of a user is used up
	}{
		"one photo": {toolsbot.OpPhotoPDF, []string{"a"}, 24}, "two photos": {toolsbot.OpPhotoPDF, []string{"a", "b"}, 8},
		"looking into a file": {toolsbot.OpFileInfo, []string{"a"}, 24}, "cleaning": {toolsbot.OpFileClean, []string{"a"}, 8},
	} {
		t.Run(name, func(t *testing.T) {
			p := &ports{t: t, media: admission.New(1, nil, nil)}
			svc := toolsbot.NewService(toolsbot.Ports{Files: p, Converter: p, Media: p.media}, toolsbot.Operations{tt.op})
			job := toolsbot.Job{User: "u", Operation: tt.op, Files: tt.files}
			for range tt.runs {
				res, err := svc.Run(t.Context(), job)
				require.NoError(t, err)
				res.Release()
			}
			_, err := svc.Run(t.Context(), job)
			require.ErrorIs(t, err, admission.ErrRate)
			require.Equal(t, tt.runs, p.downloads, "a refused operation downloads nothing")
		})
	}
}
