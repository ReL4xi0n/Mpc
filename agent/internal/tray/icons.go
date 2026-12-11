package tray

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
)

// Status colours of the tray icon.
var (
	Green = color.RGBA{R: 0x22, G: 0xa5, B: 0x4a, A: 0xff} // connected
	Amber = color.RGBA{R: 0xf0, G: 0xa0, B: 0x20, A: 0xff} // connecting / paused
	Grey  = color.RGBA{R: 0x8a, G: 0x8f, B: 0x98, A: 0xff} // offline / replaced
)

const icoSize = 32

// ICO returns a 32×32 filled circle of colour c as a single-entry ICO file whose image is
// a PNG (supported by Windows Vista and later). The edge is anti-aliased with 4×4 supersampling.
func ICO(c color.RGBA) []byte {
	img := image.NewNRGBA(image.Rect(0, 0, icoSize, icoSize))
	const (
		ss     = 4
		center = icoSize / 2.0
		radius = icoSize/2.0 - 1
	)
	for y := 0; y < icoSize; y++ {
		for x := 0; x < icoSize; x++ {
			hits := 0
			for sy := 0; sy < ss; sy++ {
				for sx := 0; sx < ss; sx++ {
					dx := float64(x) + (float64(sx)+0.5)/ss - center
					dy := float64(y) + (float64(sy)+0.5)/ss - center
					if dx*dx+dy*dy <= radius*radius {
						hits++
					}
				}
			}
			if hits == 0 {
				continue
			}
			img.SetNRGBA(x, y, color.NRGBA{R: c.R, G: c.G, B: c.B, A: uint8(int(c.A) * hits / (ss * ss))})
		}
	}
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, img); err != nil {
		panic(err) // encoding an in-memory NRGBA image cannot fail
	}

	const headerLen = 6 + 16 // ICONDIR + one ICONDIRENTRY
	out := make([]byte, headerLen, headerLen+pngBuf.Len())
	binary.LittleEndian.PutUint16(out[0:], 0)   // reserved
	binary.LittleEndian.PutUint16(out[2:], 1)   // type: icon
	binary.LittleEndian.PutUint16(out[4:], 1)   // image count
	out[6] = icoSize                            // width
	out[7] = icoSize                            // height
	out[8] = 0                                  // palette colours
	out[9] = 0                                  // reserved
	binary.LittleEndian.PutUint16(out[10:], 1)  // colour planes
	binary.LittleEndian.PutUint16(out[12:], 32) // bits per pixel
	binary.LittleEndian.PutUint32(out[14:], uint32(pngBuf.Len()))
	binary.LittleEndian.PutUint32(out[18:], headerLen)
	return append(out, pngBuf.Bytes()...)
}
