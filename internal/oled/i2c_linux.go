//go:build linux

package oled

import (
	"fmt"
	"os"

	"golang.org/x/sys/unix"
)

const i2cSlave = 0x0703

type dev struct {
	f      *os.File
	sh1106 bool
}

// Open opens an SSD1306 (or SH1106 if sh1106) on /dev/i2c-<bus> at addr.
func Open(bus, addr int, sh1106, rotate bool) (Display, error) {
	f, err := os.OpenFile(fmt.Sprintf("/dev/i2c-%d", bus), os.O_RDWR, 0)
	if err != nil {
		return nil, err
	}
	if err := unix.IoctlSetInt(int(f.Fd()), i2cSlave, addr); err != nil {
		f.Close()
		return nil, err
	}
	d := &dev{f: f, sh1106: sh1106}
	segRemap, comScan := byte(0xA1), byte(0xC8)
	if rotate {
		segRemap, comScan = 0xA0, 0xC0
	}
	init := []byte{0xAE, 0xD5, 0x80, 0xA8, 0x3F, 0xD3, 0x00, 0x40, 0x8D, 0x14, 0x20, 0x00,
		segRemap, comScan, 0xDA, 0x12, 0x81, 0x8F, 0xD9, 0xF1, 0xDB, 0x40, 0xA4, 0xA6, 0xAF}
	if sh1106 {
		init = []byte{0xAE, 0xD5, 0x80, 0xA8, 0x3F, 0xD3, 0x00, 0x40, 0xAD, 0x8B, segRemap, comScan,
			0xDA, 0x12, 0x81, 0x8F, 0xD9, 0x22, 0xDB, 0x35, 0xA4, 0xA6, 0xAF}
	}
	if err := d.cmd(init...); err != nil {
		f.Close()
		return nil, err
	}
	return d, nil
}

func (d *dev) cmd(c ...byte) error {
	for _, b := range c {
		if _, err := d.f.Write([]byte{0x00, b}); err != nil {
			return err
		}
	}
	return nil
}

func (d *dev) Show(fr *Frame) error {
	if d.sh1106 {
		for page := 0; page < 8; page++ {
			if err := d.cmd(0xB0+byte(page), 0x02, 0x10); err != nil {
				return err
			}
			if err := d.data(fr[page*W : (page+1)*W]); err != nil {
				return err
			}
		}
		return nil
	}
	if err := d.cmd(0x21, 0, W-1, 0x22, 0, 7); err != nil {
		return err
	}
	return d.data(fr[:])
}

func (d *dev) data(b []byte) error {
	for len(b) > 0 {
		n := min(len(b), 32)
		if _, err := d.f.Write(append([]byte{0x40}, b[:n]...)); err != nil {
			return err
		}
		b = b[n:]
	}
	return nil
}

func (d *dev) SetContrast(c byte) error { return d.cmd(0x81, c) }

func (d *dev) Power(on bool) error {
	if on {
		return d.cmd(0xAF)
	}
	return d.cmd(0xAE)
}

func (d *dev) Close() error {
	_ = d.Power(false)
	return d.f.Close()
}
