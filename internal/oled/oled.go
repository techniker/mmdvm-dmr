// Package oled drives 128x64 SSD1306 / SH1106 displays over I2C.
package oled

import "errors"

const (
	W = 128
	H = 64
)

// Frame is a 1-bit framebuffer in display page layout (8 pages x 128 columns).
type Frame [H / 8 * W]byte

// Clear blanks the frame.
func (f *Frame) Clear() { *f = Frame{} }

// Set sets or clears a pixel.
func (f *Frame) Set(x, y int, on bool) {
	if x < 0 || x >= W || y < 0 || y >= H {
		return
	}
	i := (y/8)*W + x
	if on {
		f[i] |= 1 << (y % 8)
	} else {
		f[i] &^= 1 << (y % 8)
	}
}

// Rect fills a rectangle.
func (f *Frame) Rect(x, y, w, h int, on bool) {
	for yy := y; yy < y+h; yy++ {
		for xx := x; xx < x+w; xx++ {
			f.Set(xx, yy, on)
		}
	}
}

// Text draws a string at (x,y) with integer scale; inverse draws dark on light.
// Returns the x position after the text.
func (f *Frame) Text(x, y int, s string, scale int, inverse bool) int {
	if scale < 1 {
		scale = 1
	}
	for _, r := range s {
		if r < 0x20 || r > 0x7E {
			r = '?'
		}
		g := font5x7[r-0x20]
		for col := 0; col < 6; col++ {
			var bits byte
			if col < 5 {
				bits = g[col]
			}
			for row := 0; row < 8; row++ {
				on := bits&(1<<row) != 0
				if inverse {
					on = !on
				}
				for dx := 0; dx < scale; dx++ {
					for dy := 0; dy < scale; dy++ {
						f.Set(x+col*scale+dx, y+row*scale+dy, on)
					}
				}
			}
		}
		x += 6 * scale
		if x >= W {
			break
		}
	}
	return x
}

// TextWidth is the pixel width of s at scale.
func TextWidth(s string, scale int) int { return len(s) * 6 * scale }

// Display is a physical display.
type Display interface {
	Show(f *Frame) error
	SetContrast(c byte) error
	Power(on bool) error
	Close() error
}

// ErrUnsupported is returned on platforms without I2C support.
var ErrUnsupported = errors.New("oled: not supported on this platform")
