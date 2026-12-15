package window

import (
	"bytes"
	"image/png"
	"testing"

	"github.com/stretchr/testify/require"

	"mpc/internal/logo"
)

func TestFitSize(t *testing.T) {
	// a big screen gets the preferred size
	w, h := fitSize(1920, 1080)
	require.Equal(t, prefWidth, w)
	require.Equal(t, prefHeight, h)
	// a small laptop screen: never larger than 90% of the screen (a larger window would be
	// placed off-screen when centred)
	w, h = fitSize(1366, 768)
	require.LessOrEqual(t, w, 1366*9/10)
	require.LessOrEqual(t, h, 768*9/10)
	// unknown screen size (0): the preferred size
	w, h = fitSize(0, 0)
	require.Equal(t, prefWidth, w)
	require.Equal(t, prefHeight, h)
}

func TestIconImage(t *testing.T) {
	ico := logo.ICO(logo.Blue, logo.Mint, 16, 32, 256)
	for want, width := range map[int]int{16: 16, 20: 32, 32: 32, 48: 256, 512: 256} {
		data, err := iconImage(ico, want)
		require.NoError(t, err)
		img, err := png.Decode(bytes.NewReader(data))
		require.NoError(t, err)
		require.Equal(t, width, img.Bounds().Dx(), "want %d", want)
	}

	_, err := iconImage([]byte{0, 0, 1, 0}, 16)
	require.Error(t, err)
	_, err = iconImage(nil, 16)
	require.Error(t, err)
}
