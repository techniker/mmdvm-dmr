package edge

import (
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// MMDVM_HS hats (HS_Hat, Dual Hat, ZUMspot RPi) wire the STM32's NRST to
// GPIO21 and BOOT0 to GPIO20. The MCU powers up together with the Pi; during
// the Pi's boot the GPIO pull-down on NRST and noise on the UART can leave the
// firmware in a state where it never answers on the serial port. Only a
// hardware reset recovers it, so the driver pulses NRST (with BOOT0 held low,
// i.e. run from flash, not the ROM bootloader) before opening the modem and
// whenever it stops answering.

// gpioUART reports whether the modem port is the Pi's own UART (a hat on the
// header) rather than a USB modem, whose reset lines are not on the header.
func gpioUART(port string) bool {
	for _, p := range []string{"/dev/ttyAMA", "/dev/serial", "/dev/ttyS"} {
		if strings.HasPrefix(port, p) {
			return true
		}
	}
	return false
}

// resetModem pulses the hat's reset line. It returns false when no reset was
// done (disabled, USB modem, or pinctrl missing).
func (n *Node) resetModem(c ModemCfg) bool {
	if c.ResetPin <= 0 || !gpioUART(c.Port) {
		return false
	}
	if _, err := exec.LookPath("pinctrl"); err != nil {
		return false
	}
	set := func(pin int, args ...string) error {
		return exec.Command("pinctrl", append([]string{"set", strconv.Itoa(pin)}, args...)...).Run()
	}
	if c.BootPin > 0 {
		_ = set(c.BootPin, "op", "dl") // run from flash
	}
	if err := set(c.ResetPin, "op", "dl"); err != nil {
		n.log.Warn("modem reset failed", "pin", c.ResetPin, "err", err)
		return false
	}
	time.Sleep(100 * time.Millisecond)
	_ = set(c.ResetPin, "op", "dh")
	time.Sleep(50 * time.Millisecond)
	// Release both lines to the hat's own pull resistors, as after power-up.
	_ = set(c.ResetPin, "ip", "pn")
	if c.BootPin > 0 {
		_ = set(c.BootPin, "ip", "pd")
	}
	// STM32 start-up plus the firmware's ADF7021 initialisation.
	time.Sleep(1500 * time.Millisecond)
	n.log.Info("modem reset", "resetPin", c.ResetPin, "bootPin", c.BootPin)
	return true
}
