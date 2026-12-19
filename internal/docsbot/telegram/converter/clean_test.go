package converter

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/convert"
)

func TestCleanRefusal(t *testing.T) {
	t.Parallel()
	dirty := []convert.MetaBlock{convert.BlockPDFInfo}
	tests := []struct {
		name string
		info convert.FileInfo
		want error // nil: «🧹 Очистить» is offered
	}{
		{"metadata found", convert.FileInfo{Type: convert.FilePDF, Blocks: dirty}, nil},
		{"nothing found", convert.FileInfo{Type: convert.FilePDF}, errNothingToClean},
		{"user password: nothing could be read, so nothing is called clean", convert.FileInfo{Type: convert.FilePDF, Encrypted: true, NeedsPassword: true}, convert.ErrEncrypted},
		{"owner password", convert.FileInfo{Type: convert.FilePDF, Encrypted: true, Blocks: dirty}, errOwnerPassword},
		{"signed", convert.FileInfo{Type: convert.FilePDF, Signed: true, Blocks: dirty}, errSigned},
		{"signed, nothing found", convert.FileInfo{Type: convert.FilePDF, Signed: true}, errNothingToClean},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			err := cleanRefusal(tt.info)

			require.Equal(t, tt.want == nil, canClean(tt.info))
			if tt.want == nil {
				require.NoError(t, err)
				return
			}
			require.ErrorIs(t, err, tt.want)
		})
	}
}
