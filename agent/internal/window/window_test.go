package window

import (
	"bytes"
	"image/color"
	"testing"

	"github.com/stretchr/testify/require"

	"mpc/internal/tray"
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
	ico := tray.ICO(color.RGBA{R: 31, G: 95, B: 191, A: 255})
	img, err := iconImage(ico)
	require.NoError(t, err)
	require.True(t, bytes.HasPrefix(img, []byte("\x89PNG")), "the single ICO entry is a PNG")

	_, err = iconImage([]byte{0, 0, 1, 0})
	require.Error(t, err)
	_, err = iconImage(nil)
	require.Error(t, err)
}
