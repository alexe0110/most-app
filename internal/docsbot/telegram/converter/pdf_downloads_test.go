package converter_test

import (
	"strconv"
	"strings"
	"testing"

	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/docsbottest"
	"github.com/alexe0110/most-app/internal/docsbot/telegram/converter"
	"github.com/alexe0110/most-app/internal/platform/convert"
	"github.com/alexe0110/most-app/internal/platform/tg"
)

// userTurn is one thing the user does; it is built when its turn comes, as a
// button is pressed on the last message the bot sent.
type userTurn func(h *convHarness) *models.Update

func command(cmd string) userTurn {
	return func(*convHarness) *models.Update { return commandUpdate(cmd) }
}

func press(data string) userTurn {
	return func(h *convHarness) *models.Update { return callbackOn(data, h.lastMsg()) }
}

func typed(text string) userTurn {
	return func(*convHarness) *models.Update { return convText(text) }
}

func sendPDF(fileID string) userTurn {
	return func(*convHarness) *models.Update {
		return namedDocumentUpdate(fileID, "application/pdf", fileID+".pdf")
	}
}

// fromConvert starts «Действия с PDF» in /convert with the file and goes on with turns.
func fromConvert(fileID string, turns ...userTurn) []userTurn {
	return append([]userTurn{command("convert"), press("conv:pdfops"), sendPDF(fileID)}, turns...)
}

// offline makes the downloads of one turn fail.
func offline(turn userTurn) userTurn {
	return func(h *convHarness) *models.Update {
		h.failDownloads = true
		return turn(h)
	}
}

func online(turn userTurn) userTurn {
	return func(h *convHarness) *models.Update {
		h.failDownloads = false
		return turn(h)
	}
}

// The file is read when it arrives and when the operation runs; no other turn of
// the dialogue fetches it.
func TestConvertPDF_downloads(t *testing.T) {
	t.Parallel()
	const badRange, stored = "Не понял, какие страницы", docsbot.DocumentID("stored")
	card := func(op string) userTurn { return press("conv:q:" + string(stored) + ":" + op) }
	tests := []struct {
		name  string
		turns []userTurn
		want  []string // the downloaded files, in order
		pages int      // of the one result; 0 when nothing is sent
		shown string   // part of the last text; "" when it does not matter
	}{
		{"rotate", fromConvert("in3", press("conv:p:rot")), []string{"in3", "in3"}, 3, ""},
		{"keep", fromConvert("in3", press("conv:p:keep"), typed("1-2")), []string{"in3", "in3"}, 2, ""},
		{"drop", fromConvert("in3", press("conv:p:drop"), typed("1-2")), []string{"in3", "in3"}, 1, ""},
		{
			"merge with one added", fromConvert("in3", press("conv:p:merge"), sendPDF("add2"), press("conv:done")),
			[]string{"in3", "add2", "in3", "add2"}, 5, "",
		},
		{
			"merge with two added", fromConvert("in3", press("conv:p:merge"), sendPDF("add2"), sendPDF("add1"), press("conv:done")),
			[]string{"in3", "add2", "add1", "in3", "add2", "add1"}, 6, "",
		},
		{"page past the end", fromConvert("in3", press("conv:p:keep"), typed("4")), []string{"in3"}, 0, badRange},
		{"not a range", fromConvert("in3", press("conv:p:keep"), typed("abc")), []string{"in3"}, 0, badRange},
		{"no pages left", fromConvert("in3", press("conv:p:drop"), typed("1-3")), []string{"in3"}, 0, badRange},
		{"corrected range", fromConvert("in3", press("conv:p:keep"), typed("4"), typed("3")), []string{"in3", "in3"}, 1, ""},
		{
			"another source brings its own page count",
			append(fromConvert("in3", press("conv:p:keep")), fromConvert("in7", press("conv:p:keep"), typed("4-7"))...),
			[]string{"in3", "in7", "in7"}, 4, "",
		},
		{
			"a shorter source brings its own page count",
			append(fromConvert("in7", press("conv:p:keep")), fromConvert("in3", press("conv:p:keep"), typed("4-7"))...),
			[]string{"in7", "in3"}, 0, badRange,
		},
		{"cancel at the menu", fromConvert("in3", press("conv:cancel")), []string{"in3"}, 0, "Вышел из конвертера"},
		{"cancel at the range", fromConvert("in3", press("conv:p:keep"), press("conv:cancel")), []string{"in3"}, 0, "Вышел из конвертера"},
		{"cancel at the merge", fromConvert("in3", press("conv:p:merge"), press("conv:cancel")), []string{"in3"}, 0, "Вышел из конвертера"},
		{"stored: rotate", []userTurn{card("rot")}, []string{"pdf-src"}, 3, ""},
		{"stored: keep, past the wrong recorded page count", []userTurn{card("keep"), typed("1-2")}, []string{"pdf-src", "pdf-src"}, 2, ""},
		{"stored: corrected range", []userTurn{card("drop"), typed("9"), typed("1")}, []string{"pdf-src", "pdf-src"}, 2, ""},
		{
			"stored: merge", []userTurn{card("merge"), sendPDF("add2"), press("conv:done")},
			[]string{"pdf-src", "add2", "pdf-src", "add2"}, 5, "",
		},
		{"range typed after cancel", fromConvert("in3", press("conv:p:keep"), press("conv:cancel"), typed("1")), []string{"in3"}, 0, ""},
		{"operation pressed after cancel", fromConvert("in3", press("conv:cancel"), press("conv:p:keep")), []string{"in3"}, 0, "Эта кнопка уже не работает"},
		{
			"a failed rotation keeps the page count",
			fromConvert("in3", offline(press("conv:p:rot")), online(press("conv:p:keep")), typed("4")),
			[]string{"in3", "in3"}, 0, badRange,
		},
		{
			"a failed range keeps the page count",
			fromConvert("in3", press("conv:p:keep"), offline(typed("1")), online(typed("4")), typed("3")),
			[]string{"in3", "in3", "in3"}, 1, "",
		},
		{
			"an encrypted part is not added",
			fromConvert("in3", press("conv:p:merge"), sendPDF("locked"), sendPDF("add2"), press("conv:done")),
			[]string{"in3", "locked", "add2", "in3", "add2"}, 5, "",
		},
		{"metadata view", []userTurn{press("conv:i:" + string(infoDocID))}, []string{"file-word"}, 0, "Ann Author"},
		{"metadata cleaning", []userTurn{press("conv:cl:" + string(infoDocID))}, []string{"file-word"}, 1, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newConvHarness(t)
			for id, pages := range map[string]int{"in3": 3, "in7": 7, "add1": 1, "add2": 2, "pdf-src": 3} {
				h.serve(id, testPDF(t, pages))
			}
			h.serve("locked", encryptedPDF(t, "secret"))
			// The recorded page count is wrong on purpose: it is not trusted.
			h.repo.Seed(docsbot.Document{
				ID: stored, UserID: docsbottest.TestUserID, Status: docsbot.StatusSaved, Kind: docsbot.KindDocument,
				MIME: "application/pdf", Title: "Договор.pdf", TgFileID: "pdf-src", TgFileUniqueID: "u", PageCount: 1,
			})
			seedFile(h, "application/pdf", "word", fixtureFile(t, "word.pdf"))
			ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)

			for _, turn := range tt.turns {
				h.bot.ProcessUpdate(ctx, turn(h))
			}

			require.Equal(t, tt.want, h.downloads)
			require.Contains(t, h.lastShown(), tt.shown)
			if tt.pages == 0 {
				require.Empty(t, h.docs)
				return
			}
			require.Len(t, h.docs, 1)
			require.Equal(t, tt.pages, pdfPages(t, h.docs[0].data))
		})
	}
}

// A second merge holds only its own files.
func TestConvertPDF_secondMergeStartsEmpty(t *testing.T) {
	t.Parallel()
	h := newConvHarness(t)
	for id, pages := range map[string]int{"a": 3, "b": 1, "c": 2, "d": 4} {
		h.serve(id, testPDF(t, pages))
	}
	turns := append(
		fromConvert("a", press("conv:p:merge"), sendPDF("b"), press("conv:done")),
		fromConvert("c", press("conv:p:merge"), sendPDF("d"), press("conv:done"))...,
	)

	for _, turn := range turns {
		h.bot.ProcessUpdate(t.Context(), turn(h))
	}

	require.Equal(t, []string{"a", "b", "a", "b", "c", "d", "c", "d"}, h.downloads)
	require.Len(t, h.docs, 2)
	require.Equal(t, 4, pdfPages(t, h.docs[0].data))
	require.Equal(t, 6, pdfPages(t, h.docs[1].data))
}

// The check made when the file arrived is not trusted at execution: the bytes
// downloaded then decide.
func TestConvertPDF_fileChangedAfterTheCheck(t *testing.T) {
	t.Parallel()
	garbage := func(*testing.T) []byte { return []byte("not a pdf") }
	onePage := func(t *testing.T) []byte { return testPDF(t, 1) }
	locked := func(t *testing.T) []byte { return encryptedPDF(t, "secret") }
	overPages := func(t *testing.T) []byte { return testPDF(t, convert.MaxPDFPages+1) }
	atPageLimit := func(t *testing.T) []byte { return testPDF(t, convert.MaxPDFPages) }
	overBytes := func(*testing.T) []byte { return make([]byte, convert.MaxInputBytes+1) }
	tests := []struct {
		name    string
		changed func(*testing.T) []byte
		turns   []userTurn // the last one runs the operation
		want    string
		retry   bool // the session stays for another try
	}{
		{"fewer pages than the range", onePage, []userTurn{press("conv:p:keep"), typed("2-3")}, "Не понял, какие страницы", true},
		{"no pages left of the shorter file", onePage, []userTurn{press("conv:p:drop"), typed("1")}, "Не понял, какие страницы", true},
		{"garbage at the range", garbage, []userTurn{press("conv:p:keep"), typed("1")}, "Не получилось открыть PDF", false},
		{"garbage at the rotation", garbage, []userTurn{press("conv:p:rot")}, "Не получилось открыть PDF", true},
		{"garbage at the merge", garbage, []userTurn{press("conv:p:merge"), sendPDF("add"), press("conv:done")}, "Не получилось открыть PDF", false},
		{"encrypted at the range", locked, []userTurn{press("conv:p:keep"), typed("1")}, "Не получилось открыть PDF", false},
		{"encrypted at the merge", locked, []userTurn{press("conv:p:merge"), sendPDF("add"), press("conv:done")}, "Не получилось открыть PDF", false},
		{"over the page limit at the range", overPages, []userTurn{press("conv:p:keep"), typed("1")}, "500", false},
		{"merge over the page limit", atPageLimit, []userTurn{press("conv:p:merge"), sendPDF("add"), press("conv:done")}, "500", false},
		{"merge over the byte limit", overBytes, []userTurn{press("conv:p:merge"), sendPDF("add"), press("conv:done")}, "20", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newConvHarness(t)
			h.serve("in", testPDF(t, 3))
			h.serve("add", testPDF(t, 1))
			ctx := t.Context()
			for _, turn := range fromConvert("in") {
				h.bot.ProcessUpdate(ctx, turn(h))
			}
			h.serve("in", tt.changed(t))

			for _, turn := range tt.turns {
				h.bot.ProcessUpdate(ctx, turn(h))
			}

			require.Empty(t, h.docs)
			require.Contains(t, h.lastShown(), tt.want)
			h.bot.ProcessUpdate(ctx, commandUpdate("cancel"))
			require.Equal(t, tt.retry, strings.Contains(h.lastText(), "Вышел из конвертера"), "got %q", h.lastText())
		})
	}
}

// A merge that cannot be built any more fetches nothing further: the parts after
// the failed one stay on the server.
func TestConvertPDF_mergeStopsAtTheFirstFailedDownload(t *testing.T) {
	t.Parallel()
	const half = convert.MaxInputBytes/2 + 1
	tests := []struct {
		name   string
		grown  map[string]int // parts that are larger at the end than when they were added
		finish userTurn
		want   []string // what the last turn downloads
		shown  string
		retry  bool // the session stays for another try
	}{
		{"the first part is over the limit", map[string]int{"a": convert.MaxInputBytes + 1}, press("conv:done"), []string{"a"}, "20\u00a0МБ", false},
		{"a later part overflows the total", map[string]int{"a": half, "b": half}, press("conv:done"), []string{"a", "b"}, "20\u00a0МБ", false},
		{"a download fails", nil, offline(press("conv:done")), []string{"a"}, converter.TextConvertDownloadFailed, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newConvHarness(t)
			for id, pages := range map[string]int{"a": 1, "b": 2, "c": 3} {
				h.serve(id, testPDF(t, pages))
			}
			ctx := t.Context()
			for _, turn := range fromConvert("a", press("conv:p:merge"), sendPDF("b"), sendPDF("c")) {
				h.bot.ProcessUpdate(ctx, turn(h))
			}
			require.Equal(t, []string{"a", "b", "c"}, h.downloads, "each part is checked once when it arrives")
			for id, size := range tt.grown {
				h.serve(id, make([]byte, size))
			}

			h.bot.ProcessUpdate(ctx, tt.finish(h))

			require.Equal(t, tt.want, h.downloads[3:])
			require.Empty(t, h.docs)
			require.Contains(t, h.lastShown(), tt.shown)
			if !tt.retry {
				h.bot.ProcessUpdate(ctx, commandUpdate("cancel"))
				require.NotContains(t, h.lastText(), "Вышел из конвертера", "the session is gone")
				return
			}
			h.bot.ProcessUpdate(ctx, online(press("conv:done"))(h))
			require.Equal(t, []string{"a", "a", "b", "c"}, h.downloads[3:], "a retry fetches each part once")
			require.Len(t, h.docs, 1)
			require.Equal(t, 6, pdfPages(t, h.docs[0].data))
		})
	}
}

func TestConvertPDF_encryptedSourceOpensNoStep(t *testing.T) {
	t.Parallel()
	h := newConvHarness(t)
	h.serve("locked", encryptedPDF(t, "secret"))
	h.serve("in", testPDF(t, 2))
	ctx := t.Context()

	for _, turn := range fromConvert("locked") {
		h.bot.ProcessUpdate(ctx, turn(h))
	}

	require.Contains(t, h.lastShown(), "Не получилось открыть PDF")
	require.Equal(t, []string{"locked"}, h.downloads)
	require.NotContains(t, h.allMarkups(), "conv:p:", "no operations are offered")

	h.bot.ProcessUpdate(ctx, sendPDF("in")(h))
	require.Contains(t, h.lastMarkup(), "conv:p:keep", "the bot still waits for a PDF")
}

// BenchmarkConvertPDF_keepPages runs the whole /convert dialogue that keeps half
// of a 100-page PDF, the fake Bot API included.
func BenchmarkConvertPDF_keepPages(b *testing.B) {
	h := newConvHarness(b)
	h.serve("pdf-in", testPDF(b, 100))
	b.ReportAllocs()
	for i := 0; b.Loop(); i++ {
		// A user of its own: one user would run out of the media rate limit.
		ctx := tg.ContextWithUserID(b.Context(), "user-"+strconv.Itoa(i))
		for _, turn := range fromConvert("pdf-in", press("conv:p:keep"), typed("1-50")) {
			h.bot.ProcessUpdate(ctx, turn(h))
		}
	}
	b.StopTimer()
	require.Equal(b, b.N, len(h.docs), "one result per dialogue")
	b.ReportMetric(float64(len(h.downloads))/float64(b.N), "downloads/op")
}
