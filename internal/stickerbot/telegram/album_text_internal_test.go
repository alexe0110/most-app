package telegram

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPlural(t *testing.T) {
	for n, want := range map[int]string{
		0: "картинок", 1: "картинка", 2: "картинки", 4: "картинки", 5: "картинок", 10: "картинок",
		11: "картинок", 12: "картинок", 14: "картинок", 21: "картинка", 22: "картинки", 111: "картинок",
	} {
		require.Equal(t, want, plural(n, imageOne, imageFew, imageMany), n)
	}
}
