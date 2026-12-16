// Package vocoder runs AMBE+2 transcoding through the dmr-vocoder helper.
//
// The helper speaks a tiny binary protocol on stdin/stdout:
//
//	start          -> "VOC1"
//	'D' + 9 bytes  -> 320 bytes PCM16LE (8 kHz, 20 ms)
//	'E' + 320 bytes-> 9 bytes AMBE (72-bit DMR frame with FEC)
//	'P'            -> "PONG"
//
// The vocoder keeps per-stream state, so every active stream gets its own
// helper process (a Session). Idle processes are kept for reuse.
package vocoder

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"runtime"
	"sync"
	"time"
)

// FrameSamples is the PCM frame size for one AMBE frame (20 ms at 8 kHz).
const FrameSamples = 160

// silence is a valid AMBE+2 silence frame as used in DMR.
var silence = [9]byte{0xB9, 0xE8, 0x81, 0x52, 0x61, 0x73, 0x00, 0x2A, 0x6B}

// Pool hands out vocoder sessions.
type Pool struct {
	cmd  []string
	max  int
	log  *slog.Logger
	mu   sync.Mutex
	idle []*proc
	busy int
	ok   bool
	err  error
}

// DefaultCommand picks the helper invocation for this platform:
// native on 32/64-bit ARM Linux, through qemu-arm-static elsewhere.
func DefaultCommand(path string) []string {
	if runtime.GOOS == "linux" && runtime.GOARCH == "arm" {
		return []string{path}
	}
	if q, err := exec.LookPath("qemu-arm-static"); err == nil {
		return []string{q, path}
	}
	if q, err := exec.LookPath("qemu-arm"); err == nil {
		return []string{q, path}
	}
	return []string{path}
}

// NewPool creates a pool and probes the helper once.
func NewPool(cmd []string, max int, log *slog.Logger) *Pool {
	if log == nil {
		log = slog.Default()
	}
	if max <= 0 {
		max = 4
	}
	p := &Pool{cmd: cmd, max: max, log: log}
	if len(cmd) == 0 {
		p.err = errors.New("no vocoder configured")
		return p
	}
	if _, err := os.Stat(cmd[len(cmd)-1]); err != nil {
		p.err = fmt.Errorf("vocoder helper missing: %w", err)
		log.Warn("vocoder unavailable", "err", p.err)
		return p
	}
	pr, err := p.spawn()
	if err != nil {
		p.err = err
		log.Warn("vocoder unavailable", "err", err)
		return p
	}
	p.ok = true
	p.idle = append(p.idle, pr)
	log.Info("vocoder ready", "cmd", cmd, "max", max)
	return p
}

// Available reports whether real transcoding works.
func (p *Pool) Available() bool { return p.ok }

// Err returns the probe error, if any.
func (p *Pool) Err() error { return p.err }

// Stats reports busy and idle process counts.
func (p *Pool) Stats() (busy, idle, max int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.busy, len(p.idle), p.max
}

type proc struct {
	cmd *exec.Cmd
	in  io.WriteCloser
	out *bufio.Reader
	mu  sync.Mutex
	bad bool
}

func (p *Pool) spawn() (*proc, error) {
	c := exec.Command(p.cmd[0], p.cmd[1:]...)
	in, err := c.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := c.StdoutPipe()
	if err != nil {
		return nil, err
	}
	c.Stderr = os.Stderr
	if err := c.Start(); err != nil {
		return nil, err
	}
	pr := &proc{cmd: c, in: in, out: bufio.NewReader(out)}
	hello := make([]byte, 4)
	done := make(chan error, 1)
	go func() { _, err := io.ReadFull(pr.out, hello); done <- err }()
	select {
	case err := <-done:
		if err != nil || string(hello) != "VOC1" {
			pr.kill()
			return nil, fmt.Errorf("vocoder handshake failed: %v %q", err, hello)
		}
	case <-time.After(20 * time.Second):
		pr.kill()
		return nil, errors.New("vocoder handshake timeout")
	}
	return pr, nil
}

func (pr *proc) kill() {
	pr.bad = true
	_ = pr.in.Close()
	if pr.cmd.Process != nil {
		_ = pr.cmd.Process.Kill()
	}
	_ = pr.cmd.Wait()
}

// Session is one vocoder instance dedicated to a stream.
type Session struct {
	pool *Pool
	pr   *proc
}

// ErrBusy is returned when all helper slots are in use.
var ErrBusy = errors.New("all vocoder channels busy")

// Acquire gets a session. Sessions must be released.
func (p *Pool) Acquire() (*Session, error) {
	if !p.ok {
		return &Session{pool: p}, nil // silent fallback
	}
	p.mu.Lock()
	if n := len(p.idle); n > 0 {
		pr := p.idle[n-1]
		p.idle = p.idle[:n-1]
		p.busy++
		p.mu.Unlock()
		return &Session{pool: p, pr: pr}, nil
	}
	if p.busy >= p.max {
		p.mu.Unlock()
		return nil, ErrBusy
	}
	p.busy++
	p.mu.Unlock()
	pr, err := p.spawn()
	if err != nil {
		p.mu.Lock()
		p.busy--
		p.mu.Unlock()
		return nil, err
	}
	return &Session{pool: p, pr: pr}, nil
}

// Release returns the session to the pool.
func (s *Session) Release() {
	if s == nil || s.pr == nil {
		return
	}
	p := s.pool
	p.mu.Lock()
	p.busy--
	if !s.pr.bad && len(p.idle) < 2 {
		p.idle = append(p.idle, s.pr)
		p.mu.Unlock()
	} else {
		p.mu.Unlock()
		s.pr.kill()
	}
	s.pr = nil
}

// Decode converts one 72-bit DMR AMBE frame to 160 PCM samples.
func (s *Session) Decode(ambe [9]byte, pcm []int16) error {
	if len(pcm) < FrameSamples {
		return errors.New("pcm buffer too small")
	}
	if s.pr == nil {
		clear(pcm[:FrameSamples])
		return nil
	}
	pr := s.pr
	pr.mu.Lock()
	defer pr.mu.Unlock()
	var req [10]byte
	req[0] = 'D'
	copy(req[1:], ambe[:])
	if _, err := pr.in.Write(req[:]); err != nil {
		pr.bad = true
		return err
	}
	var buf [FrameSamples * 2]byte
	if _, err := io.ReadFull(pr.out, buf[:]); err != nil {
		pr.bad = true
		return err
	}
	for i := 0; i < FrameSamples; i++ {
		pcm[i] = int16(binary.LittleEndian.Uint16(buf[2*i:]))
	}
	return nil
}

// Encode converts 160 PCM samples to one 72-bit DMR AMBE frame.
func (s *Session) Encode(pcm []int16) ([9]byte, error) {
	if len(pcm) < FrameSamples {
		return silence, errors.New("pcm buffer too small")
	}
	if s.pr == nil {
		return silence, nil
	}
	pr := s.pr
	pr.mu.Lock()
	defer pr.mu.Unlock()
	var req [1 + FrameSamples*2]byte
	req[0] = 'E'
	for i := 0; i < FrameSamples; i++ {
		binary.LittleEndian.PutUint16(req[1+2*i:], uint16(pcm[i]))
	}
	if _, err := pr.in.Write(req[:]); err != nil {
		pr.bad = true
		return silence, err
	}
	var out [9]byte
	if _, err := io.ReadFull(pr.out, out[:]); err != nil {
		pr.bad = true
		return silence, err
	}
	return out, nil
}

// Silence returns the AMBE silence frame.
func Silence() [9]byte { return silence }
