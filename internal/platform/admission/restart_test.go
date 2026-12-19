package admission

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRestartClearsAdmissionState(t *testing.T) {
	old := New(1, nil, nil)
	_, release, err := old.Acquire(t.Context(), "user", Single)
	require.NoError(t, err)
	defer release()

	restarted := New(1, nil, nil)
	_, releaseAfterRestart, err := restarted.Acquire(t.Context(), "user", Batch)
	require.NoError(t, err)
	releaseAfterRestart()
}
