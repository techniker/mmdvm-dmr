// mmdvm-probe opens the modem with the production driver and reports the
// handshake, then prints received DMR frames. For bring-up of new hats.
package main

import (
	"flag"
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"time"

	"go.bug.st/serial"

	"sixtopia.net/mmdvm-dmr/internal/mmdvm"
)

func main() {
	port := flag.String("port", "/dev/ttyAMA0", "serial port")
	raw := flag.Bool("raw", false, "raw serial test only")
	doScan := flag.Bool("scan", false, "scan colour codes and print traffic")
	freqList := flag.String("freqs", "433625000", "comma-separated RX frequencies in Hz to scan")
	secs := flag.Int("seconds", 180, "scan duration")
	fwDebug := flag.Bool("fwdebug", false, "enable firmware debug output")
	showFrames := flag.Bool("frames", false, "log every received burst")
	doBER := flag.Bool("bersweep", false, "sweep RX offset and measure BER (hold PTT)")
	from := flag.Int("from", -1500, "sweep start offset (Hz)")
	to := flag.Int("to", 1500, "sweep end offset (Hz)")
	step := flag.Int("step", 250, "sweep step (Hz)")
	dwellS := flag.Float64("dwell", 3, "seconds per sweep step")
	rxOffset := flag.Int("rxoffset", 0, "RX offset in Hz")
	sweep := flag.Bool("sweep", false, "sweep RX offset -2000..+2000 Hz instead of colour codes")
	flag.Parse()
	if *raw {
		p, err := serial.Open(*port, &serial.Mode{BaudRate: 115200})
		if err != nil {
			fmt.Println("open:", err)
			os.Exit(1)
		}
		_ = p.SetReadTimeout(50 * time.Millisecond)
		n, err := p.Write([]byte{0xE0, 0x03, 0x00})
		fmt.Println("write", n, err)
		buf := make([]byte, 256)
		deadline := time.Now().Add(2 * time.Second)
		var got []byte
		for time.Now().Before(deadline) {
			n, err := p.Read(buf)
			if err != nil {
				fmt.Println("read err:", err)
				break
			}
			got = append(got, buf[:n]...)
		}
		fmt.Printf("raw reply (%d bytes): %x\n", len(got), got)
		return
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelDebug}))
	f0 := uint32(433625000)
	if v, err := strconv.ParseUint(strings.Split(*freqList, ",")[0], 10, 32); err == nil {
		f0 = uint32(v)
	}
	m, err := mmdvm.Open(mmdvm.Config{Port: *port, Speed: 115200, RXFreq: uint32(int(f0) + *rxOffset), TXFreq: f0,
		RFLevel: 100, RXLevel: 50, TXLevel: 50, ColorCode: 1, TXInvert: true, TXDelayMs: 100, Debug: *fwDebug}, log)
	if err != nil {
		fmt.Println("open:", err)
		os.Exit(1)
	}
	defer m.Close()
	time.Sleep(time.Second)
	fmt.Printf("status: %+v\n", m.Status())
	if *doBER {
		fmt.Printf("BER sweep around %d Hz - hold PTT now\n", f0)
		berSweep(m, m.Config(), f0, *from, *to, *step, time.Duration(*dwellS*float64(time.Second)))
		return
	}
	if *showFrames {
		fmt.Printf("logging frames for %ds on %d Hz (offset %d) - transmit now\n", *secs, f0, *rxOffset)
		frames(m, time.Duration(*secs)*time.Second)
		return
	}
	if *doScan {
		var fs []uint32
		for _, x := range strings.Split(*freqList, ",") {
			if v, err := strconv.ParseUint(strings.TrimSpace(x), 10, 32); err == nil {
				fs = append(fs, uint32(v))
			}
		}
		go watchCD(m)
		if *sweep {
			var offs []uint32
			for _, f := range fs {
				for o := -2000; o <= 2000; o += 500 {
					offs = append(offs, uint32(int(f)+o))
				}
			}
			fmt.Printf("sweeping offsets %v for %ds - transmit now\n", offs, *secs)
			sweepFreqs(m, m.Config(), offs, 3*time.Second, time.Duration(*secs)*time.Second)
		} else {
			fmt.Printf("scanning CC 0-15 on %v for %ds - transmit now\n", fs, *secs)
			scan(m, m.Config(), fs, 1500*time.Millisecond, time.Duration(*secs)*time.Second)
		}
	}
}
