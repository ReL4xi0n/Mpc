package logo

import (
	"bytes"
	"encoding/binary"
	"image/color"
	"image/png"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRender(t *testing.T) {
	for _, size := range []int{16, 32, 256} {
		img := Render(size, Blue, Mint)
		at := func(x, y float64) color.NRGBA { return img.NRGBAAt(int(x*float64(size)/32), int(y*float64(size)/32)) }
		require.Zero(t, at(0, 0).A, "the corner is transparent")
		require.Equal(t, color.NRGBA(Blue), at(16, 3), "tile")
		require.Equal(t, color.NRGBA(Mint), at(16, 18), "dot")
	}
	img := Render(64, Blue, Mint)
	require.Equal(t, color.NRGBA(White), img.NRGBAAt(15, 36), "left half of the M")
	require.Equal(t, color.NRGBA(White), img.NRGBAAt(48, 36), "right half of the M")
}

func TestICO(t *testing.T) {
	sizes := []int{16, 32, 256}
	ico := ICO(Blue, Mint, sizes...)
	require.Equal(t, []byte{0, 0, 1, 0, 3, 0}, ico[:6])
	end := 6 + 16*len(sizes)
	for i, size := range sizes {
		e := ico[6+16*i:]
		require.Equal(t, byte(size), e[0]) // 256 is stored as 0
		n, off := int(binary.LittleEndian.Uint32(e[8:])), int(binary.LittleEndian.Uint32(e[12:]))
		require.Equal(t, end, off)
		img, err := png.Decode(bytes.NewReader(ico[off : off+n]))
		require.NoError(t, err)
		require.Equal(t, size, img.Bounds().Dx())
		end = off + n
	}
	require.Len(t, ico, end)
}

// The committed SVG copies must match the geometry: run `go generate ./internal/logo`.
func TestCommittedSVGIsCurrent(t *testing.T) {
	for _, p := range []string{"../../../assets/logo.svg", "../../../extension/icons/logo.svg"} {
		b, err := os.ReadFile(p)
		require.NoError(t, err)
		require.Equal(t, SVG(), strings.ReplaceAll(string(b), "\r\n", "\n"), p)
	}
}
