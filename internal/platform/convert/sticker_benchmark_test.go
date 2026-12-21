package convert

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"math/rand/v2"
	"os"
	"path/filepath"
	"runtime"
	"runtime/metrics"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/admission"
)

const stickerBenchDir = "STICKER_BENCH_FIXTURES"

// TestGenerateWideStickerBenchmarkFixture streams a single 16-bit RGBA row.
// The decoder will allocate the full row and frame; fixture creation does not.
func TestGenerateWideStickerBenchmarkFixture(t *testing.T) {
	dir := os.Getenv(stickerBenchDir)
	if dir == "" {
		t.Skip("set " + stickerBenchDir + " to generate synthetic fixtures")
	}
	require.NoError(t, os.MkdirAll(dir, 0o755))
	header := make([]byte, 13)
	binary.BigEndian.PutUint32(header, maxPixels)
	binary.BigEndian.PutUint32(header[4:], 1)
	header[8], header[9] = 16, 6 // RGBA, 16 bits per channel
	var compressed bytes.Buffer
	z := zlib.NewWriter(&compressed)
	_, err := z.Write([]byte{0}) // no PNG row filter
	require.NoError(t, err)
	pixel := []byte{0xff, 0xff, 0x00, 0x00, 0x00, 0x00, 0x80, 0x00}
	block := bytes.Repeat(pixel, 8192)
	for remaining := maxPixels; remaining > 0; remaining -= min(remaining, 8192) {
		_, err := z.Write(block[:min(remaining, 8192)*len(pixel)])
		require.NoError(t, err)
	}
	require.NoError(t, z.Close())
	data := appendBenchmarkPNGChunk([]byte(pngSignature), "IHDR", header)
	data = appendBenchmarkPNGChunk(data, "IDAT", compressed.Bytes())
	data = appendBenchmarkPNGChunk(data, "IEND", nil)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "wide.png"), data, 0o600))
}

func appendBenchmarkPNGChunk(data []byte, kind string, body []byte) []byte {
	data = binary.BigEndian.AppendUint32(data, uint32(len(body)))
	start := len(data)
	data = append(data, kind...)
	data = append(data, body...)
	return binary.BigEndian.AppendUint32(data, crc32.ChecksumIEEE(data[start:]))
}

// TestGenerateStickerBenchmarkFixtures is opt-in so fixture allocation happens
// in a different process from the render high-water measurement.
func TestGenerateStickerBenchmarkFixtures(t *testing.T) {
	dir := os.Getenv(stickerBenchDir)
	if dir == "" {
		t.Skip("set " + stickerBenchDir + " to generate synthetic fixtures")
	}
	require.NoError(t, os.MkdirAll(dir, 0o755))
	img := image.NewNRGBA(image.Rect(0, 0, 5000, 5000))
	for y := range 5000 {
		for x := range 5000 {
			img.SetNRGBA(x, y, color.NRGBA{R: uint8(x / 20), G: uint8(y / 20), B: uint8((x + y) / 40), A: 255})
		}
	}
	jpg := jpegWithOrientation(t, img, 6)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "jpeg.jpg"), jpg, 0o600))

	alpha := image.NewNRGBA64(img.Bounds())
	rng := rand.New(rand.NewPCG(1, 2))
	// 400 noisy rows keep the encoded input substantial, within MaxInputBytes.
	for i := range 400 * 5000 * 8 {
		alpha.Pix[i] = uint8(rng.IntN(256))
	}
	for y := 400; y < 5000; y++ {
		for x := range 5000 {
			alpha.SetNRGBA64(x, y, color.NRGBA64{R: uint16(x / 20 * 257), G: uint16(y / 20 * 257), A: uint16((x + y) / 40 * 257)})
		}
	}
	f, err := os.Create(filepath.Join(dir, "png16.png"))
	require.NoError(t, err)
	encErr := png.Encode(f, alpha)
	require.NoError(t, f.Close())
	require.NoError(t, encErr)
	info, err := os.Stat(f.Name())
	require.NoError(t, err)
	require.LessOrEqual(t, info.Size(), int64(MaxInputBytes))
}

// BenchmarkStickerRender measures independent downloaded inputs, render work,
// and retained outputs for one wave of admitted operations. For process RSS
// or cgroup memory.peak run each sub-benchmark in its own process.
func BenchmarkStickerRender(b *testing.B) {
	dir := os.Getenv(stickerBenchDir)
	if dir == "" {
		b.Skip("set " + stickerBenchDir + " to the pre-generated fixtures")
	}
	for _, fixture := range []string{"jpeg.jpg", "png16.png", "webp.webp", "wide.png"} {
		for _, mosaic := range []bool{false, true} {
			kind := "sticker"
			if mosaic {
				kind = "tiles"
			}
			for _, n := range []int{admission.DefaultSlots, admission.MaxSlots} {
				b.Run(fmt.Sprintf("%s/%s/%d", fixture, kind, n), func(b *testing.B) {
					benchmarkStickerWave(b, filepath.Join(dir, fixture), mosaic, n)
				})
			}
		}
	}
}

func benchmarkStickerWave(b *testing.B, path string, mosaic bool, n int) {
	info, err := os.Stat(path)
	require.NoError(b, err)
	require.LessOrEqual(b, info.Size(), int64(MaxInputBytes))
	budget := admission.New(n, nil, nil)
	runtime.GC()
	stop := sampleRenderMemory()
	var outputBytes atomic.Int64
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		var wg sync.WaitGroup
		ready := make(chan struct{}, n)
		start := make(chan struct{})
		outputs := make([][][]byte, n)
		for j := range n {
			wg.Go(func() {
				ctx, release, err := budget.Acquire(b.Context(), fmt.Sprintf("%d-%d", i, j), admission.Batch)
				if err != nil {
					b.Error(err)
					ready <- struct{}{}
					return
				}
				defer release()
				data, err := os.ReadFile(path)
				ready <- struct{}{}
				<-start
				if err != nil {
					b.Error(err)
					return
				}
				if mosaic {
					outputs[j], err = TilesPNG(ctx, data, 10, 5, 100, stickerLimit)
				} else {
					var out []byte
					out, err = StickerPNG(ctx, data, stickerSide, stickerLimit)
					outputs[j] = [][]byte{out}
				}
				if err != nil {
					b.Error(err)
				}
				for _, out := range outputs[j] {
					outputBytes.Add(int64(len(out)))
				}
				runtime.KeepAlive(data)
			})
		}
		for range n {
			<-ready
		}
		close(start)
		wg.Wait()
		runtime.KeepAlive(outputs)
	}
	b.StopTimer()
	peak := stop()
	b.ReportMetric(float64(n)*float64(info.Size()), "input-B/wave")
	b.ReportMetric(float64(outputBytes.Load())/float64(b.N), "output-B/wave")
	b.ReportMetric(float64(peak.heap), "heap-objects-peak-B")
	b.ReportMetric(float64(peak.memory), "go-memory-peak-B")
}

type renderMemory struct{ heap, memory uint64 }

// sampleRenderMemory samples allocated heap objects and the runtime's soft
// memory-limit accounting. These samples are lower bounds on transient peaks.
func sampleRenderMemory() func() renderMemory {
	stop := make(chan struct{})
	done := make(chan renderMemory, 1)
	go func() {
		samples := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}, {Name: "/memory/classes/total:bytes"}, {Name: "/memory/classes/heap/released:bytes"}}
		var peak renderMemory
		ticker := time.NewTicker(10 * time.Millisecond)
		defer ticker.Stop()
		for {
			metrics.Read(samples)
			peak.heap = max(peak.heap, samples[0].Value.Uint64())
			peak.memory = max(peak.memory, samples[1].Value.Uint64()-samples[2].Value.Uint64())
			select {
			case <-ticker.C:
			case <-stop:
				done <- peak
				return
			}
		}
	}()
	return func() renderMemory {
		close(stop)
		return <-done
	}
}
