// Package mmdvm drives an MMDVM / MMDVM_HS modem over its serial protocol
// (DMR only). Framing: 0xE0, length (1 byte, or 0 + extended byte), type, payload.
package mmdvm

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync"
	"time"

	"go.bug.st/serial"
)

const (
	frameStart = 0xE0

	cmdGetVersion = 0x00
	cmdGetStatus  = 0x01
	cmdSetConfig  = 0x02
	cmdSetMode    = 0x03
	cmdSetFreq    = 0x04

	cmdDMRData1   = 0x18
	cmdDMRLost1   = 0x19
	cmdDMRData2   = 0x1A
	cmdDMRLost2   = 0x1B
	cmdPOCSAGData = 0x50
	cmdDMRShortLC = 0x1C
	cmdDMRStart   = 0x1D
	cmdDMRAbort   = 0x1E

	respACK = 0x70
	respNAK = 0x7F

	modeIdle = 0
	modeDMR  = 2

	// Control byte flags on received DMR frames.
	SyncData  = 0x40
	SyncAudio = 0x20
	IdleRX    = 0x80
)

// Config holds the radio parameters sent to the modem.
type Config struct {
	Port      string
	Speed     int
	RXFreq    uint32 // Hz, offsets already applied
	TXFreq    uint32
	RFLevel   float64 // 0..100 %
	RXLevel   float64
	TXLevel   float64
	ColorCode uint8
	Duplex    bool
	RXInvert  bool
	TXInvert  bool
	PTTInvert bool
	TXDelayMs int
	DMRDelay  uint8
	Debug     bool // firmware debug messages (bring-up only)
	// POCSAG enables the paging transmitter on POCSAGFreq (Hz, offset
	// applied; 0 = TX frequency).
	POCSAG     bool
	POCSAGFreq uint32
}

func (c Config) pocsagFreq() uint32 {
	if c.POCSAGFreq != 0 {
		return c.POCSAGFreq
	}
	return c.TXFreq
}

// Frame is one DMR burst received from (or sent to) the modem.
type Frame struct {
	Slot    uint8 // 1 or 2
	Control byte  // SyncData|dataType, SyncAudio|seq, or seq for voice
	Burst   [33]byte
	Lost    bool // modem lost sync for this slot (end of transmission without terminator)
	RSSIRaw uint16
	HasRSSI bool
	At      time.Time
}

// Status mirrors the modem GET_STATUS answer.
type Status struct {
	Protocol    uint8
	Description string
	Mode        uint8
	TX          bool
	CD          bool
	Lockout     bool
	Space1      uint8
	Space2      uint8
	SpacePOCSAG uint8
	Faults      []string
	LastStatus  time.Time
	Online      bool
}

// Modem is a running modem session.
type Modem struct {
	cfg  Config
	port io.ReadWriteCloser
	log  *slog.Logger

	rx       chan Frame
	resp     chan []byte
	done     chan struct{}
	wmu      sync.Mutex
	retuneMu sync.Mutex

	mu       sync.Mutex
	status   Status
	txQueue  [3][][34]byte // per slot: control + burst
	modeSent time.Time
	closed   bool
	paging   bool // a POCSAG page is on air: DMR feeding pauses
}

// Open opens the serial port, performs the version handshake and configures the modem.
func Open(cfg Config, log *slog.Logger) (*Modem, error) {
	if cfg.Speed == 0 {
		cfg.Speed = 115200
	}
	p, err := serial.Open(cfg.Port, &serial.Mode{BaudRate: cfg.Speed})
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", cfg.Port, err)
	}
	_ = p.SetReadTimeout(50 * time.Millisecond)
	return start(cfg, p, log)
}

func start(cfg Config, port io.ReadWriteCloser, log *slog.Logger) (*Modem, error) {
	if log == nil {
		log = slog.Default()
	}
	m := &Modem{cfg: cfg, port: port, log: log,
		rx: make(chan Frame, 64), resp: make(chan []byte, 8), done: make(chan struct{})}
	go m.reader()
	if err := m.init(); err != nil {
		m.Close()
		return nil, err
	}
	go m.loop()
	return m, nil
}

// RX delivers received DMR frames.
func (m *Modem) RX() <-chan Frame { return m.rx }

// Status returns a copy of the latest modem status.
func (m *Modem) Status() Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.status
	s.Online = time.Since(s.LastStatus) < 2*time.Second
	return s
}

// Config returns the active configuration.
func (m *Modem) Config() Config { return m.cfg }

// Write queues a burst for transmission on the given slot (1 or 2).
// On a simplex hotspot only slot 2 is transmitted.
func (m *Modem) Write(slot uint8, control byte, burst []byte) error {
	if slot != 1 && slot != 2 {
		return errors.New("invalid slot")
	}
	if len(burst) != 33 {
		return errors.New("burst must be 33 bytes")
	}
	var b [34]byte
	b[0] = control
	copy(b[1:], burst)
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return io.ErrClosedPipe
	}
	if len(m.txQueue[slot]) > 200 {
		return errors.New("tx queue full")
	}
	m.txQueue[slot] = append(m.txQueue[slot], b)
	return nil
}

// QueueLen reports the number of bursts waiting for the modem on a slot.
func (m *Modem) QueueLen(slot uint8) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.txQueue[slot&3])
}

// StartTX keys or unkeys the transmitter (duplex boards).
func (m *Modem) StartTX(on bool) error {
	v := byte(0)
	if on {
		v = 1
	}
	return m.send(cmdDMRStart, []byte{v})
}

// Abort drops queued bursts for a slot and tells the modem to stop.
func (m *Modem) Abort(slot uint8) error {
	m.mu.Lock()
	m.txQueue[slot&3] = nil
	m.mu.Unlock()
	return m.send(cmdDMRAbort, []byte{slot})
}

// Reconfigure sends new frequencies and modem configuration (e.g. a colour
// code scan during bring-up) without reopening the port.
func (m *Modem) Reconfigure(cfg Config) error {
	m.cfg = cfg
	m.mu.Lock()
	proto := m.status.Protocol
	desc := m.status.Description
	m.mu.Unlock()
	f := make([]byte, 14)
	putLE32(f[1:], cfg.RXFreq)
	putLE32(f[5:], cfg.TXFreq)
	f[9] = level(cfg.RFLevel)
	putLE32(f[10:], m.cfg.pocsagFreq())
	if len(desc) >= 6 && desc[:6] == "DVMEGA" {
		f = f[:9]
	}
	if err := m.send(cmdSetFreq, f); err != nil {
		return err
	}
	if _, err := m.await(respACK, 2*time.Second); err != nil {
		return err
	}
	if err := m.send(cmdSetConfig, m.configPayload(proto)); err != nil {
		return err
	}
	_, err := m.await(respACK, 2*time.Second)
	return err
}

// Retune moves the hat to new frequencies between transmissions without
// reopening the port: idle, new frequencies, back to DMR (the hat applies
// them on the mode change). Takes a few milliseconds.
func (m *Modem) Retune(rxFreq, txFreq uint32) error {
	m.retuneMu.Lock()
	defer m.retuneMu.Unlock()
	m.mu.Lock()
	desc := m.status.Description
	m.mu.Unlock()
	for drained := false; !drained; { // stale acknowledgements
		select {
		case <-m.resp:
		default:
			drained = true
		}
	}
	step := func(cmd byte, p []byte) error {
		if err := m.send(cmd, p); err != nil {
			return err
		}
		_, err := m.await(respACK, time.Second)
		return err
	}
	if err := step(cmdSetMode, []byte{modeIdle}); err != nil {
		return fmt.Errorf("retune idle: %w", err)
	}
	cfg := m.cfg
	cfg.RXFreq, cfg.TXFreq = rxFreq, txFreq
	f := make([]byte, 14)
	putLE32(f[1:], cfg.RXFreq)
	putLE32(f[5:], cfg.TXFreq)
	f[9] = level(cfg.RFLevel)
	putLE32(f[10:], cfg.pocsagFreq())
	if len(desc) >= 6 && desc[:6] == "DVMEGA" {
		f = f[:9]
	}
	ferr := step(cmdSetFreq, f)
	if err := step(cmdSetMode, []byte{modeDMR}); err != nil {
		return fmt.Errorf("retune back to DMR: %w", err)
	}
	if ferr != nil {
		return fmt.Errorf("retune frequency: %w", ferr)
	}
	m.cfg = cfg
	return nil
}

// POCSAGBatchBytes is the size of one POCSAG batch (sync + 16 codewords).
const POCSAGBatchBytes = 68

// SendPOCSAG transmits POCSAG batches: the hat leaves DMR for idle, sends
// the page (with its own preamble) on the POCSAG frequency and returns to
// DMR. DMR reception and transmission pause meanwhile (about 0.5 s per
// batch plus the preamble). freq (Hz, offset applied) moves the paging
// transmitter first; 0 keeps the configured one.
func (m *Modem) SendPOCSAG(batches [][POCSAGBatchBytes]byte, freq uint32) error {
	if !m.cfg.POCSAG {
		return errors.New("POCSAG is not enabled on the modem")
	}
	m.retuneMu.Lock()
	defer m.retuneMu.Unlock()
	m.mu.Lock()
	m.paging = true
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		m.paging = false
		m.mu.Unlock()
	}()
	for drained := false; !drained; {
		select {
		case <-m.resp:
		default:
			drained = true
		}
	}
	step := func(cmd byte, p []byte) error {
		if err := m.send(cmd, p); err != nil {
			return err
		}
		_, err := m.await(respACK, time.Second)
		return err
	}
	if err := step(cmdSetMode, []byte{modeIdle}); err != nil {
		return fmt.Errorf("pocsag: leaving DMR: %w", err)
	}
	back := func() error { return step(cmdSetMode, []byte{modeDMR}) }
	if freq != 0 && freq != m.cfg.pocsagFreq() {
		m.mu.Lock()
		desc := m.status.Description
		m.mu.Unlock()
		if len(desc) >= 6 && desc[:6] == "DVMEGA" {
			_ = back()
			return errors.New("pocsag: this modem cannot change the paging frequency")
		}
		f := make([]byte, 14)
		putLE32(f[1:], m.cfg.RXFreq)
		putLE32(f[5:], m.cfg.TXFreq)
		f[9] = level(m.cfg.RFLevel)
		putLE32(f[10:], freq)
		if err := step(cmdSetFreq, f); err != nil {
			_ = back()
			return fmt.Errorf("pocsag: setting %d Hz: %w", freq, err)
		}
		m.cfg.POCSAGFreq = freq
	}
	for _, b := range batches {
		deadline := time.Now().Add(10 * time.Second)
		for {
			m.mu.Lock()
			space := m.status.SpacePOCSAG
			m.mu.Unlock()
			if space > 0 {
				break
			}
			if time.Now().After(deadline) {
				_ = back()
				return errors.New("pocsag: modem buffer stays full")
			}
			time.Sleep(50 * time.Millisecond)
		}
		if err := m.send(cmdPOCSAGData, b[:]); err != nil {
			_ = back()
			return err
		}
		m.mu.Lock()
		if m.status.SpacePOCSAG > 0 {
			m.status.SpacePOCSAG--
		}
		m.mu.Unlock()
	}
	// 1200 bit/s: 544 bits per batch, 576 bits of preamble plus TX delay.
	air := time.Duration(len(batches)*544+576)*time.Second/1200 + time.Duration(m.cfg.TXDelayMs)*time.Millisecond
	time.Sleep(air)
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
		if st := m.Status(); !st.TX && time.Since(st.LastStatus) < 500*time.Millisecond {
			break
		}
	}
	if err := back(); err != nil {
		return fmt.Errorf("pocsag: back to DMR: %w", err)
	}
	return nil
}

// Close stops the session.
func (m *Modem) Close() error {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil
	}
	m.closed = true
	m.mu.Unlock()
	close(m.done)
	_ = m.send(cmdSetMode, []byte{modeIdle})
	return m.port.Close()
}

func (m *Modem) send(cmd byte, payload []byte) error {
	n := 3 + len(payload)
	var buf []byte
	if n > 255 {
		buf = make([]byte, 0, n+1)
		buf = append(buf, frameStart, 0, byte(n+1-255), cmd)
	} else {
		buf = make([]byte, 0, n)
		buf = append(buf, frameStart, byte(n), cmd)
	}
	buf = append(buf, payload...)
	m.wmu.Lock()
	defer m.wmu.Unlock()
	_, err := m.port.Write(buf)
	return err
}

func level(p float64) byte {
	if p < 0 {
		p = 0
	}
	if p > 100 {
		p = 100
	}
	return byte(p*2.55 + 0.5)
}

func (m *Modem) await(cmd byte, timeout time.Duration) ([]byte, error) {
	t := time.NewTimer(timeout)
	defer t.Stop()
	for {
		select {
		case r := <-m.resp:
			switch {
			case r[0] == cmd:
				return r, nil
			case r[0] == respACK:
				return r, nil
			case r[0] == respNAK:
				reason := byte(0)
				if len(r) > 2 {
					reason = r[2]
				}
				return r, fmt.Errorf("modem NAK for command 0x%02X, reason %d", r[1], reason)
			}
		case <-t.C:
			return nil, fmt.Errorf("timeout waiting for modem response to 0x%02X", cmd)
		}
	}
}

func (m *Modem) init() error {
	time.Sleep(500 * time.Millisecond)
	var ver []byte
	var err error
	for i := 0; i < 6; i++ {
		if err = m.send(cmdGetVersion, nil); err != nil {
			return err
		}
		if ver, err = m.await(cmdGetVersion, 1500*time.Millisecond); err == nil && ver[0] == cmdGetVersion {
			break
		}
	}
	if err != nil {
		return fmt.Errorf("modem not responding: %w", err)
	}
	proto := byte(1)
	if len(ver) > 1 {
		proto = ver[1]
	}
	desc := ""
	switch proto {
	case 1:
		d := ver[2:]
		for i, c := range d {
			if c == 0 {
				d = d[:i]
				break
			}
		}
		desc = string(d)
	case 2:
		if len(ver) > 21 {
			desc = string(ver[21:])
		}
	default:
		return fmt.Errorf("unsupported modem protocol version %d", proto)
	}
	m.mu.Lock()
	m.status.Protocol = proto
	m.status.Description = desc
	m.mu.Unlock()
	m.log.Info("modem", "protocol", proto, "description", desc)

	// Frequencies + RF power.
	f := make([]byte, 14)
	f[0] = 0
	putLE32(f[1:], m.cfg.RXFreq)
	putLE32(f[5:], m.cfg.TXFreq)
	f[9] = level(m.cfg.RFLevel)
	putLE32(f[10:], m.cfg.pocsagFreq())
	if len(desc) >= 6 && desc[:6] == "DVMEGA" {
		f = f[:9]
	}
	if err := m.send(cmdSetFreq, f); err != nil {
		return err
	}
	if _, err := m.await(respACK, 2*time.Second); err != nil {
		return fmt.Errorf("set frequency: %w", err)
	}

	if err := m.send(cmdSetConfig, m.configPayload(proto)); err != nil {
		return err
	}
	if _, err := m.await(respACK, 2*time.Second); err != nil {
		return fmt.Errorf("set config: %w", err)
	}
	if err := m.send(cmdSetMode, []byte{modeDMR}); err != nil {
		return err
	}
	return nil
}

func (m *Modem) configPayload(proto byte) []byte {
	c := m.cfg
	flags := byte(0)
	if c.RXInvert {
		flags |= 0x01
	}
	if c.TXInvert {
		flags |= 0x02
	}
	if c.PTTInvert {
		flags |= 0x04
	}
	if !c.Duplex {
		flags |= 0x80
	}
	if c.Debug {
		flags |= 0x10
	}
	txDelay := byte(c.TXDelayMs / 10)
	if proto == 1 {
		b := make([]byte, 23) // frame bytes 3..25
		b[0] = flags
		b[1] = 0x02 // DMR enabled
		if c.POCSAG {
			b[1] |= 0x20
		}
		b[2] = txDelay
		b[3] = modeIdle
		b[4] = level(c.RXLevel)
		b[5] = level(c.TXLevel) // CW id level
		b[6] = c.ColorCode
		b[7] = c.DMRDelay
		b[8] = 128
		b[10] = level(c.TXLevel)
		b[13] = 128 // TX DC offset
		b[14] = 128 // RX DC offset
		return b
	}
	b := make([]byte, 37) // frame bytes 3..39
	b[0] = flags
	b[1] = 0x02
	b[3] = txDelay
	b[4] = modeIdle
	b[5] = 128
	b[6] = 128
	b[7] = level(c.RXLevel)
	b[8] = level(c.TXLevel)
	b[10] = level(c.TXLevel)
	b[26] = c.ColorCode
	b[27] = c.DMRDelay
	b[28] = 128
	return b
}

func putLE32(b []byte, v uint32) {
	b[0], b[1], b[2], b[3] = byte(v), byte(v>>8), byte(v>>16), byte(v>>24)
}

// reader parses frames from the serial port.
func (m *Modem) reader() {
	buf := make([]byte, 512)
	var acc []byte
	for {
		select {
		case <-m.done:
			return
		default:
		}
		n, err := m.port.Read(buf)
		if err != nil {
			if errors.Is(err, io.EOF) {
				time.Sleep(20 * time.Millisecond)
				continue
			}
			select {
			case <-m.done:
				return
			default:
			}
			m.log.Error("modem read", "err", err)
			time.Sleep(200 * time.Millisecond)
			continue
		}
		acc = append(acc, buf[:n]...)
		for {
			frame, rest, ok := parseFrame(acc)
			if !ok {
				acc = rest
				break
			}
			acc = rest
			m.handle(frame)
		}
		if len(acc) > 4096 {
			acc = acc[:0]
		}
	}
}

// parseFrame extracts one frame (type + payload) from b.
func parseFrame(b []byte) (frame []byte, rest []byte, ok bool) {
	for len(b) > 0 && b[0] != frameStart {
		b = b[1:]
	}
	if len(b) < 3 {
		return nil, b, false
	}
	length := int(b[1])
	hdr := 2
	if length == 0 {
		if len(b) < 4 {
			return nil, b, false
		}
		length = int(b[2]) + 255
		hdr = 3
	}
	if length < hdr+1 {
		return nil, b[1:], len(b) > 1
	}
	if len(b) < length {
		return nil, b, false
	}
	f := make([]byte, length-hdr)
	copy(f, b[hdr:length])
	return f, b[length:], true
}

func (m *Modem) handle(f []byte) {
	typ := f[0]
	p := f[1:]
	switch typ {
	case cmdDMRData1, cmdDMRData2:
		if len(p) < 34 {
			return
		}
		fr := Frame{Slot: 1, Control: p[0], At: time.Now()}
		if typ == cmdDMRData2 {
			fr.Slot = 2
		}
		copy(fr.Burst[:], p[1:34])
		if len(p) >= 36 {
			fr.RSSIRaw = uint16(p[34])<<8 | uint16(p[35])
			fr.HasRSSI = fr.RSSIRaw != 0
		}
		m.deliver(fr)
	case cmdDMRLost1, cmdDMRLost2:
		fr := Frame{Slot: 1, Lost: true, At: time.Now()}
		if typ == cmdDMRLost2 {
			fr.Slot = 2
		}
		m.deliver(fr)
	case cmdGetStatus:
		m.parseStatus(p)
	case respNAK:
		if len(f) > 2 {
			m.log.Warn("modem NAK", "command", fmt.Sprintf("0x%02X", f[1]), "reason", f[2])
		}
		select {
		case m.resp <- f:
		default:
		}
	case cmdGetVersion, respACK:
		select {
		case m.resp <- f:
		default:
		}
	case 0xF1, 0xF2, 0xF3, 0xF4, 0xF5:
		m.log.Debug("modem debug", "text", strings.TrimRight(string(p), "\x00"), "raw", fmt.Sprintf("%x", p))
	}
}

func (m *Modem) deliver(fr Frame) {
	select {
	case m.rx <- fr:
	default:
		m.log.Warn("modem rx queue full, dropping frame")
	}
}

func (m *Modem) parseStatus(p []byte) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := &m.status
	var flags byte
	switch s.Protocol {
	case 2:
		if len(p) < 4 {
			return
		}
		s.Mode = p[0]
		flags = p[1]
		// v2: [mode][flags][reserved][dstar][dmr1][dmr2]...
		if len(p) > 5 {
			s.Space1, s.Space2 = p[4], p[5]
		}
	default:
		if len(p) < 6 {
			return
		}
		s.Mode = p[1]
		flags = p[2]
		s.Space1, s.Space2 = p[4], p[5]
		if len(p) > 9 {
			s.SpacePOCSAG = p[9]
		}
	}
	s.TX = flags&0x01 != 0
	s.Lockout = flags&0x10 != 0
	s.CD = flags&0x40 != 0
	s.Faults = s.Faults[:0]
	if flags&0x02 != 0 {
		s.Faults = append(s.Faults, "adc_overflow")
	}
	if flags&0x04 != 0 {
		s.Faults = append(s.Faults, "rx_overflow")
	}
	if flags&0x08 != 0 {
		s.Faults = append(s.Faults, "tx_overflow")
	}
	if flags&0x20 != 0 {
		s.Faults = append(s.Faults, "dac_overflow")
	}
	s.LastStatus = time.Now()
}

// loop polls status and feeds queued bursts to the modem as buffer space allows.
func (m *Modem) loop() {
	statusTick := time.NewTicker(250 * time.Millisecond)
	feedTick := time.NewTicker(10 * time.Millisecond)
	defer statusTick.Stop()
	defer feedTick.Stop()
	for {
		select {
		case <-m.done:
			return
		case <-statusTick.C:
			_ = m.send(cmdGetStatus, nil)
		case <-feedTick.C:
			m.mu.Lock()
			paging := m.paging
			m.mu.Unlock()
			if paging {
				continue
			}
			for slot := uint8(1); slot <= 2; slot++ {
				m.mu.Lock()
				space := &m.status.Space1
				if slot == 2 {
					space = &m.status.Space2
				}
				var next *[34]byte
				needMode := len(m.txQueue[slot]) > 0 && m.status.Mode != modeDMR && time.Since(m.modeSent) > 500*time.Millisecond
				if needMode {
					m.modeSent = time.Now()
				}
				if len(m.txQueue[slot]) > 0 && *space > 1 && !needMode {
					b := m.txQueue[slot][0]
					next = &b
					m.txQueue[slot] = m.txQueue[slot][1:]
					*space--
				}
				m.mu.Unlock()
				if needMode {
					// Simplex hats only transmit in DMR mode; idle mode just listens.
					_ = m.send(cmdSetMode, []byte{modeDMR})
					continue
				}
				if next != nil {
					cmd := byte(cmdDMRData1)
					if slot == 2 {
						cmd = cmdDMRData2
					}
					if err := m.send(cmd, next[:]); err != nil {
						m.log.Error("modem write", "err", err)
					}
				}
			}
		}
	}
}
