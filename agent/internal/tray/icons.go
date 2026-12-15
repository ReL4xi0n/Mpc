package tray

import (
	"image/color"

	"mpc/internal/logo"
)

// Status colours of the tray icon's tile; dark enough for the white M on top.
var (
	Green = color.RGBA{R: 0x1f, G: 0x9a, B: 0x45, A: 0xff} // connected
	Amber = color.RGBA{R: 0xd9, G: 0x8a, B: 0x10, A: 0xff} // connecting / paused
	Grey  = color.RGBA{R: 0x7b, G: 0x82, B: 0x8c, A: 0xff} // offline / replaced
)

// ICO returns the tray icon: the logo in white on a tile of colour c.
func ICO(c color.RGBA) []byte {
	return logo.ICO(c, logo.White, 16, 20, 24, 32, 48)
}
