package convert

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestOutputBufferLimit(t *testing.T) {
	var output outputBuffer
	input := make([]byte, MaxOutputBytes)
	n, err := output.Write(input)
	require.NoError(t, err)
	require.Equal(t, MaxOutputBytes, n)
	n, err = output.Write([]byte{1})
	require.ErrorIs(t, err, ErrOutputTooLarge)
	require.Zero(t, n)
	require.Len(t, output.Bytes(), MaxOutputBytes)
}
