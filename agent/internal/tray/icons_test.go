package tray

import (
	"bytes"
	"encoding/binary"
	"image/color"
	"image/png"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestICO(t *testing.T) {
	ico := ICO(Green)
	require.Equal(t, []byte{0, 0, 1, 0, 5, 0}, ico[:6])
	off := binary.LittleEndian.Uint32(ico[18:22])
	img, err := png.Decode(bytes.NewReader(ico[off:]))
	require.NoError(t, err)
	// the tile carries the status colour
	r, g, b, _ := img.At(8, 1).RGBA()
	require.Equal(t, [3]uint32{uint32(Green.R), uint32(Green.G), uint32(Green.B)}, [3]uint32{r >> 8, g >> 8, b >> 8})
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
