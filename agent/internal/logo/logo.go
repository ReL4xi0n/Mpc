// Package logo draws the Mpc logo: an M made of two halves (the PC and the AI) that meet at
// a dot (the relay), on a rounded tile. The geometry lives only here: the tray and window
// icons, the exe icon, the extension icons and assets/logo.svg all come from it.
package logo

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"strings"
)

// Brand colours.
var (
	Blue  = color.RGBA{R: 0x1f, G: 0x5f, B: 0xbf, A: 0xff} // tile
	Mint  = color.RGBA{R: 0x5f, G: 0xf0, B: 0xb4, A: 0xff} // dot
	White = color.RGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff} // the M
)

type pt struct{ x, y float64 }

// Geometry in a 32×32 box.
const (
	box       = 32.0
	corner    = 7.5
	halfWidth = 1.8 // half the stroke width of the M
	dotRadius = 3.3
)

var (
	halves = [2][3]pt{
		{{7.6, 22.9}, {7.6, 9.1}, {11.9, 13.8}},
		{{24.4, 22.9}, {24.4, 9.1}, {20.1, 13.8}},
	}
	dot = pt{16, 18.3}
)

// Render draws the logo at size×size pixels on a transparent background.
func Render(size int, tile, dotColor color.RGBA) *image.NRGBA {
	const ss = 8 // ss×ss samples per pixel
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	scale := box / float64(size)
	for y := range size {
		for x := range size {
			var r, g, b, hits int
			for sy := range ss {
				for sx := range ss {
					p := pt{(float64(x) + (float64(sx)+0.5)/ss) * scale, (float64(y) + (float64(sy)+0.5)/ss) * scale}
					c, ok := at(p, tile, dotColor)
					if !ok {
						continue
					}
					hits++
					r, g, b = r+int(c.R), g+int(c.G), b+int(c.B)
				}
			}
			if hits > 0 {
				img.SetNRGBA(x, y, color.NRGBA{R: uint8(r / hits), G: uint8(g / hits), B: uint8(b / hits), A: uint8(255 * hits / (ss * ss))})
			}
		}
	}
	return img
}

// at returns the logo's colour at p; ok is false outside the tile.
func at(p pt, tile, dotColor color.RGBA) (c color.RGBA, ok bool) {
	dx := math.Max(math.Abs(p.x-box/2)-(box/2-corner), 0)
	dy := math.Max(math.Abs(p.y-box/2)-(box/2-corner), 0)
	if math.Hypot(dx, dy) > corner {
		return color.RGBA{}, false
	}
	if math.Hypot(p.x-dot.x, p.y-dot.y) <= dotRadius {
		return dotColor, true
	}
	for _, h := range halves {
		if segDist(p, h[0], h[1]) <= halfWidth || segDist(p, h[1], h[2]) <= halfWidth {
			return White, true
		}
	}
	return tile, true
}

// segDist is the distance from p to the segment ab.
func segDist(p, a, b pt) float64 {
	vx, vy := b.x-a.x, b.y-a.y
	t := ((p.x-a.x)*vx + (p.y-a.y)*vy) / (vx*vx + vy*vy)
	t = math.Min(math.Max(t, 0), 1)
	return math.Hypot(p.x-a.x-t*vx, p.y-a.y-t*vy)
}

// PNG returns the logo as a PNG file.
func PNG(size int, tile, dotColor color.RGBA) []byte {
	var b bytes.Buffer
	if err := png.Encode(&b, Render(size, tile, dotColor)); err != nil {
		panic(err) // encoding an in-memory image cannot fail
	}
	return b.Bytes()
}

// ICO returns an ICO file with one PNG entry per size (at most 256), in the given order.
func ICO(tile, dotColor color.RGBA, sizes ...int) []byte {
	const dirLen, entryLen = 6, 16
	le := binary.LittleEndian
	head := make([]byte, dirLen+entryLen*len(sizes))
	le.PutUint16(head[2:], 1) // type: icon
	le.PutUint16(head[4:], uint16(len(sizes)))
	var data []byte
	for i, size := range sizes {
		img := PNG(size, tile, dotColor)
		e := head[dirLen+entryLen*i:]
		e[0], e[1] = byte(size), byte(size) // 256 is stored as 0
		le.PutUint16(e[4:], 1)              // colour planes
		le.PutUint16(e[6:], 32)             // bits per pixel
		le.PutUint32(e[8:], uint32(len(img)))
		le.PutUint32(e[12:], uint32(len(head)+len(data)))
		data = append(data, img...)
	}
	return append(head, data...)
}

// SVG returns the logo as an SVG file in the brand colours.
func SVG() string {
	var path strings.Builder
	for _, h := range halves {
		fmt.Fprintf(&path, "M%g %gL%g %gL%g %g", h[0].x, h[0].y, h[1].x, h[1].y, h[2].x, h[2].y)
	}
	return fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %g %g" role="img" aria-label="Mpc">
<rect width="%g" height="%g" rx="%g" fill="%s"/>
<path d="%s" fill="none" stroke="%s" stroke-width="%g" stroke-linecap="round" stroke-linejoin="round"/>
<circle cx="%g" cy="%g" r="%g" fill="%s"/>
</svg>
`, box, box, box, box, corner, hex(Blue), path.String(), hex(White), 2*halfWidth, dot.x, dot.y, dotRadius, hex(Mint))
}

func hex(c color.RGBA) string { return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B) }
