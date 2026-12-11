package tools

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestExpandPath(t *testing.T) {
	home, _ := os.UserHomeDir()
	cases := map[string]string{
		"~":                   home,
		`~\Belgeler`:          filepath.Join(home, "Belgeler"),
		"C:/Users/x/Masaüstü": `C:\Users\x\Masaüstü`,
	}
	for in, want := range cases {
		got, err := ExpandPath(in)
		require.NoError(t, err)
		require.Equal(t, want, got)
	}
	_, err := ExpandPath(`relative\x.txt`)
	require.ErrorContains(t, err, "path must be absolute")
}
