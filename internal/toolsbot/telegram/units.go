package telegram

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// The numbers of the texts, with their units. A number comes from the constant
// that enforces it, and a non-breaking space keeps its unit on the same line.

// plural picks the Russian noun form for n. Each bot has a copy for its own texts:
// sharing it would make platform a place for the bots' texts.
func plural(n int, one, few, many string) string {
	switch {
	case n%100 >= 11 && n%100 <= 14:
		return many
	case n%10 == 1:
		return one
	case n%10 >= 2 && n%10 <= 4:
		return few
	}
	return many
}

func counted(n int, one, few, many string) string {
	return fmt.Sprintf("%d\u00a0%s", n, plural(n, one, few, many))
}

// pages is «3 страницы».
func pages(n int) string { return counted(n, unitPageOne, unitPageFew, unitPageMany) }

// pageLimit is a number of pages after «до»: «20 страниц», «21 страницы».
func pageLimit(n int) string { return counted(n, unitPageFew, unitPageMany, unitPageMany) }

// files is «3 файла».
func files(n int) string { return counted(n, unitFileOne, unitFileFew, unitFileMany) }

// fileLimit is a number of files after «до»: «20 файлов», «21 файла».
func fileLimit() string { return counted(maxDraftFiles, unitFileFew, unitFileMany, unitFileMany) }

// waitText is how long to wait, after «подожди»: «10 секунд», «1 секунду». It is
// rounded up: a user who comes back in time must not be early.
func waitText(d time.Duration) string {
	seconds := int((d + time.Second - 1) / time.Second)
	return counted(max(1, seconds), unitSecondOne, unitSecondFew, unitSecondMany)
}

// minutes is a period in whole minutes after «через»: «15 минут».
func minutes(d time.Duration) string {
	return counted(int(d/time.Minute), unitMinuteOne, unitMinuteFew, unitMinuteMany)
}

// shortPages is a number of pages among other facts: «4 стр.».
func shortPages(n int) string { return fmt.Sprintf("%d\u00a0%s", n, unitPageShort) }

// dimensions is the size of a picture in pixels: «1600×1200».
func dimensions(w, h int) string { return fmt.Sprintf("%d×%d", w, h) }

// facts joins what is known about a file into one line: «PDF · 4 стр. · 620 КБ».
func facts(known ...string) string {
	return strings.Join(slices.DeleteFunc(known, func(s string) bool { return s == "" }), " · ")
}

// kilobytes is a limit in kilobytes: «300 КБ».
func kilobytes(kb int) string { return fmt.Sprintf("%d\u00a0%s", kb, unitKilobyte) }

// targetSize is a size to compress to, in bytes, as it was chosen: «2 МБ», «300 КБ».
func targetSize(n int) string {
	if n%(1<<20) == 0 {
		return megabytes(n)
	}
	return kilobytes(n >> 10)
}

// megabytes is a limit in whole megabytes: «20 МБ».
func megabytes(n int) string { return fmt.Sprintf("%d\u00a0%s", n>>20, unitMegabyte) }

// humanSize is the size of a file: «812 КБ», «3,1 МБ».
func humanSize(n int) string {
	if kb := (n + 1023) / 1024; kb < 1024 {
		return fmt.Sprintf("%d\u00a0%s", kb, unitKilobyte)
	}
	return strings.ReplaceAll(fmt.Sprintf("%.1f", float64(n)/(1<<20)), ".", ",") + "\u00a0" + unitMegabyte
}
