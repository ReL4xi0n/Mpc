package tray

import (
	"bytes"
	"encoding/binary"
	"image/color"
	"image/png"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestICOHeader(t *testing.T) {
	ico := ICO(color.RGBA{R: 0x22, G: 0xaa, B: 0x44, A: 0xff})
	require.GreaterOrEqual(t, len(ico), 22)
	require.Equal(t, []byte{0x00, 0x00, 0x01, 0x00, 0x01, 0x00}, ico[:6])

	// Directory entry: 32x32 (0 would mean 256), size and offset point at the PNG.
	require.Equal(t, byte(32), ico[6])
	require.Equal(t, byte(32), ico[7])
	size := binary.LittleEndian.Uint32(ico[14:18])
	off := binary.LittleEndian.Uint32(ico[18:22])
	require.Equal(t, uint32(22), off)
	require.Equal(t, len(ico), int(off+size))

	img, err := png.Decode(bytes.NewReader(ico[off:]))
	require.NoError(t, err)
	require.Equal(t, 32, img.Bounds().Dx())
	require.Equal(t, 32, img.Bounds().Dy())

	// Centre is the fill colour; the corner is transparent.
	r, g, b, a := img.At(16, 16).RGBA()
	require.Equal(t, [4]uint32{0x22, 0xaa, 0x44, 0xff}, [4]uint32{r >> 8, g >> 8, b >> 8, a >> 8})
	_, _, _, a = img.At(0, 0).RGBA()
	require.Zero(t, a)
}

func TestStatusLabelAndColor(t *testing.T) {
	cases := []struct {
		status string
		label  string
		col    color.RGBA
	}{
		{"connected", "Bağlı", Green},
		{"connecting", "Bağlanıyor…", Amber},
		{"paused", "Duraklatıldı", Amber},
		{"offline", "Çevrimdışı", Grey},
		{"replaced", "Başka yerde açıldı", Grey},
		{"unauthorized", "Bağlanıyor…", Amber},
		{"", "Bağlanıyor…", Amber},
	}
	for _, c := range cases {
		require.Equal(t, c.label, statusLabel(c.status), c.status)
		require.Equal(t, c.col, statusColor(c.status), c.status)
	}
}
