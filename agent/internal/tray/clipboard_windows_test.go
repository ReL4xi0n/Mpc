package tray

import (
	"os"
	"testing"

	"github.com/stretchr/testify/require"
)

// Touches the real clipboard, so it only runs with MPC_CLIPBOARD_TEST=1. The previous text is restored.
func TestCopyTextRoundTrip(t *testing.T) {
	if os.Getenv("MPC_CLIPBOARD_TEST") != "1" {
		t.Skip("set MPC_CLIPBOARD_TEST=1 to run (overwrites the clipboard briefly)")
	}
	prev, prevErr := readText()
	t.Cleanup(func() {
		if prevErr == nil {
			_ = CopyText(prev)
		}
	})

	const want = "mpc_test ığüşöç İ Masaüstü"
	require.NoError(t, CopyText(want))
	got, err := readText()
	require.NoError(t, err)
	require.Equal(t, want, got)
}
