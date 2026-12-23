package convert

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/admission"
)

// holdSlots takes every slot until the returned function is called.
func holdSlots(t *testing.T) (release func()) {
	t.Helper()
	for range maxConcurrent {
		slots <- struct{}{}
	}
	var once sync.Once
	release = func() {
		once.Do(func() {
			for range maxConcurrent {
				<-slots
			}
		})
	}
	t.Cleanup(release)
	return release
}

func TestRun_panicIsRecoveredAndSlotFreed(t *testing.T) {
	err := pdfOp(t.Context(), func(context.Context) error { panic("boom") })

	require.ErrorIs(t, err, ErrPDFInvalid)
	require.Empty(t, slots, "the slot is free once the call returned")
}

func TestMetaOp_panicIsUnreadableAndSlotFreed(t *testing.T) {
	err := metaOp(t.Context(), func(context.Context) error { panic("boom") })

	require.ErrorIs(t, err, ErrUnreadable)
	require.Empty(t, slots, "the slot is free once the call returned")
}

func TestMetaOp_errorMapping(t *testing.T) {
	tests := []struct {
		name string
		in   error
		want error
	}{
		{"parser failure", errors.New("zip: bad header"), ErrUnreadable},
		{"unsupported stays", ErrUnsupportedFormat, ErrUnsupportedFormat},
		{"encrypted stays", ErrEncrypted, ErrEncrypted},
		{"deadline", context.DeadlineExceeded, ErrTimeout},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := metaOp(t.Context(), func(context.Context) error { return tt.in })

			require.ErrorIs(t, err, tt.want)
		})
	}
}

func TestRun_slotHeldUntilWorkReturnsAfterTimeout(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	started, release := make(chan struct{}), make(chan struct{})

	err := run(ctx, func(context.Context) error {
		close(started)
		<-release
		return nil
	})

	require.ErrorIs(t, err, ErrTimeout)
	<-started
	require.Len(t, slots, 1, "the work is still running: its slot stays taken")

	close(release)
	require.Eventually(t, func() bool { return len(slots) == 0 }, 2*time.Second, 5*time.Millisecond)
}

func TestRun_neverRunsMoreThanTheCap(t *testing.T) {
	var mu sync.Mutex
	var running, peak int
	var wg sync.WaitGroup
	for range 3 * maxConcurrent {
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := run(t.Context(), func(context.Context) error {
				mu.Lock()
				running++
				peak = max(peak, running)
				mu.Unlock()
				time.Sleep(20 * time.Millisecond)
				mu.Lock()
				running--
				mu.Unlock()
				return nil
			})
			require.NoError(t, err)
		}()
	}
	wg.Wait()

	require.Equal(t, maxConcurrent, peak, "work overlaps up to the cap and not beyond")
}

// Image and PDF operations share one cap: with every slot taken each of them
// waits for a slot and gives up with the context.
func TestOperations_shareOneSemaphore(t *testing.T) {
	jpg := mustJPEG(t, noiseImage(16, 16), 80)
	pdf, err := ImagesToPDF(t.Context(), [][]byte{jpg})
	require.NoError(t, err)

	tests := []struct {
		name string
		call func(ctx context.Context) error
	}{
		{"ImagesToPDF", func(ctx context.Context) error { _, err := ImagesToPDF(ctx, [][]byte{jpg}); return err }},
		{"ToJPEG", func(ctx context.Context) error { _, err := ToJPEG(ctx, jpg); return err }},
		{"Compress", func(ctx context.Context) error { _, err := Compress(ctx, jpg, 1<<20, JPEG); return err }},
		{"TilesPreviewPNG", func(ctx context.Context) error { _, _, err := TilesPreviewPNG(ctx, jpg, 2, 1, 16, 1<<20); return err }},
		{"PageCount", func(ctx context.Context) error { _, err := PageCount(ctx, pdf); return err }},
		{"MergePDF", func(ctx context.Context) error { _, err := MergePDF(ctx, [][]byte{pdf, pdf}); return err }},
		{"SelectPages", func(ctx context.Context) error { _, err := SelectPages(ctx, pdf, "1", true); return err }},
		{"RotatePDF", func(ctx context.Context) error { _, err := RotatePDF(ctx, pdf, 90); return err }},
	}
	holdSlots(t)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
			defer cancel()

			require.ErrorIs(t, tt.call(ctx), ErrTimeout)
		})
	}
}

func TestOperations_workDoesNotStartOnExpiredContext(t *testing.T) {
	jpg := mustJPEG(t, noiseImage(16, 16), 80)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	_, err := ToJPEG(ctx, jpg)

	require.ErrorIs(t, err, ErrTimeout)
	require.Empty(t, slots)
}

func TestRun_AdmittedWorkRetainsLeaseAfterTimeout(t *testing.T) {
	b := admission.New(1, nil, nil)
	ctx, release, err := b.Acquire(t.Context(), "a", admission.Single)
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(ctx, 20*time.Millisecond)
	defer cancel()
	unblock := make(chan struct{})
	finished := make(chan struct{})
	err = run(ctx, func(context.Context) error {
		defer close(finished)
		<-unblock
		return nil
	})
	require.ErrorIs(t, err, ErrTimeout)
	release()
	_, _, err = b.Acquire(t.Context(), "a", admission.Single)
	require.ErrorIs(t, err, admission.ErrUserBusy)
	close(unblock)
	<-finished
	require.Eventually(t, func() bool {
		_, release, err := b.Acquire(t.Context(), "a", admission.Single)
		if err != nil {
			return false
		}
		release()
		return true
	}, time.Second, time.Millisecond)
}

// BenchmarkMediaAdmission measures a synthetic 25 Mpx image converted to a
// 512 px sticker with one or two simultaneously admitted operations per wave.
func BenchmarkMediaAdmission(b *testing.B) {
	img := image.NewRGBA(image.Rect(0, 0, 5000, 5000))
	for y := 0; y < 5000; y++ {
		for x := 0; x < 5000; x++ {
			img.SetRGBA(x, y, color.RGBA{R: uint8(x / 20), G: uint8(y / 20), B: uint8((x + y) / 40), A: 255})
		}
	}
	var buf bytes.Buffer
	require.NoError(b, jpeg.Encode(&buf, img, &jpeg.Options{Quality: 90}))
	raw := buf.Bytes()
	for _, slots := range []int{1, 2} {
		b.Run(strconv.Itoa(slots), func(b *testing.B) {
			budget := admission.New(slots, nil, nil)
			b.ReportAllocs()
			b.ResetTimer()
			for i := range b.N {
				var wg sync.WaitGroup
				for j := range slots {
					wg.Go(func() {
						ctx, release, err := budget.Acquire(b.Context(), fmt.Sprintf("%d-%d", i, j), admission.Single)
						if err != nil {
							b.Error(err)
							return
						}
						defer release()
						if _, err := StickerPNG(ctx, raw, 512, 512*1024); err != nil {
							b.Error(err)
						}
					})
				}
				wg.Wait()
			}
		})
	}
}
