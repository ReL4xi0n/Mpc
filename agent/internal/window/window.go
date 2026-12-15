// Package window shows the local control page in the app's own window (a WebView2 window,
// the Edge engine built into Windows 10/11) instead of the default browser.
package window

import (
	"encoding/binary"
	"errors"
)

// Preferred window size; fitSize shrinks it on small screens.
const (
	prefWidth  = 960
	prefHeight = 860
)

// fitSize returns the window size for a screen of sw×sh: the preferred size, but at most 90%
// of the screen. The window is centred, and one larger than the screen would end up off-screen.
// A zero screen size (unknown) gives the preferred size.
func fitSize(sw, sh int) (int, int) {
	w, h := prefWidth, prefHeight
	if sw > 0 {
		w = min(w, sw*9/10)
	}
	if sh > 0 {
		h = min(h, sh*9/10)
	}
	return w, h
}

// iconImage returns the image data (what CreateIconFromResourceEx takes) of the ICO entry
// that fits want pixels best: the smallest one at least that wide, else the widest.
func iconImage(ico []byte, want int) ([]byte, error) {
	const dirLen, entryLen = 6, 16
	if len(ico) < dirLen || binary.LittleEndian.Uint16(ico[2:]) != 1 {
		return nil, errors.New("window: not an ICO file")
	}
	n := int(binary.LittleEndian.Uint16(ico[4:]))
	if n == 0 || len(ico) < dirLen+n*entryLen {
		return nil, errors.New("window: not an ICO file")
	}
	var best []byte
	bestW := 0
	for i := range n {
		e := ico[dirLen+i*entryLen:]
		w := int(e[0])
		if w == 0 {
			w = 256
		}
		if best == nil || (w >= want && (bestW < want || w < bestW)) || (bestW < want && w > bestW) {
			best, bestW = e, w
		}
	}
	size := binary.LittleEndian.Uint32(best[8:])
	off := binary.LittleEndian.Uint32(best[12:])
	if uint64(off)+uint64(size) > uint64(len(ico)) || size == 0 {
		return nil, errors.New("window: ICO entry out of range")
	}
	return ico[off : off+size], nil
}
