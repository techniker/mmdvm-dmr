//go:build !linux

package oled

// Open is unavailable off Linux.
func Open(bus, addr int, sh1106, rotate bool) (Display, error) { return nil, ErrUnsupported }
