package homebrew

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"log/slog"
	"net"
	"sync"
	"time"
)

// ClientConfig configures a peer connection to a Homebrew master.
type ClientConfig struct {
	Address  string // host:port
	ID       uint32
	Password string
	Options  string // optional RPTO string
	Peer     PeerConfig
}

// ClientState is the login state machine.
type ClientState int

const (
	StateDisconnected ClientState = iota
	StateLogin
	StateAuth
	StateConfig
	StateOptions
	StateConnected
)

func (s ClientState) String() string {
	return [...]string{"disconnected", "login", "auth", "config", "options", "connected"}[s]
}

// Client is a Homebrew peer that keeps itself logged in.
type Client struct {
	cfg ClientConfig
	log *slog.Logger
	rx  chan Packet

	mu        sync.Mutex
	conn      *net.UDPConn
	state     ClientState
	lastPong  time.Time
	connected time.Time
}

// NewClient creates a client; call Run to start it.
func NewClient(cfg ClientConfig, log *slog.Logger) *Client {
	if log == nil {
		log = slog.Default()
	}
	return &Client{cfg: cfg, log: log, rx: make(chan Packet, 128)}
}

// RX delivers DMRD packets from the master.
func (c *Client) RX() <-chan Packet { return c.rx }

// State reports the login state and when the session was established.
func (c *Client) State() (ClientState, time.Time, time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.state, c.connected, c.lastPong
}

// Send transmits a DMRD packet if logged in.
func (c *Client) Send(p Packet) error {
	c.mu.Lock()
	conn, st := c.conn, c.state
	c.mu.Unlock()
	if st != StateConnected || conn == nil {
		return errors.New("not connected")
	}
	p.PeerID = c.cfg.ID
	_, err := conn.Write(p.Marshal())
	return err
}

func (c *Client) setState(s ClientState) {
	c.mu.Lock()
	if c.state != s {
		c.log.Info("homebrew", "state", s.String(), "master", c.cfg.Address)
	}
	c.state = s
	if s == StateConnected {
		c.connected = time.Now()
		c.lastPong = time.Now()
	}
	c.mu.Unlock()
}

// Run maintains the session until ctx is cancelled, reconnecting as needed.
func (c *Client) Run(ctx context.Context) {
	backoff := time.Second
	for ctx.Err() == nil {
		err := c.session(ctx)
		c.setState(StateDisconnected)
		if ctx.Err() != nil {
			return
		}
		c.log.Warn("homebrew session ended", "err", err, "retry", backoff)
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		if backoff < 30*time.Second {
			backoff *= 2
		}
	}
}

func (c *Client) session(ctx context.Context) error {
	raddr, err := net.ResolveUDPAddr("udp", c.cfg.Address)
	if err != nil {
		return err
	}
	conn, err := net.DialUDP("udp", nil, raddr)
	if err != nil {
		return err
	}
	defer conn.Close()
	c.mu.Lock()
	c.conn = conn
	c.mu.Unlock()
	defer func() { c.mu.Lock(); c.conn = nil; c.mu.Unlock() }()

	id := make([]byte, 4)
	binary.BigEndian.PutUint32(id, c.cfg.ID)
	send := func(parts ...[]byte) { _, _ = conn.Write(bytes.Join(parts, nil)) }

	c.setState(StateLogin)
	send([]byte("RPTL"), id)
	lastTx := time.Now()
	buf := make([]byte, 1024)
	ping := time.NewTicker(5 * time.Second)
	defer ping.Stop()

	for ctx.Err() == nil {
		_ = conn.SetReadDeadline(time.Now().Add(time.Second))
		n, err := conn.Read(buf)
		st, _, lastPong := c.State()
		if err != nil {
			var ne net.Error
			if !(errors.As(err, &ne) && ne.Timeout()) {
				return err
			}
		}
		select {
		case <-ping.C:
			if st == StateConnected {
				send([]byte("RPTPING"), id)
				if time.Since(lastPong) > 30*time.Second {
					return errors.New("master ping timeout")
				}
			} else if time.Since(lastTx) > 10*time.Second {
				return errors.New("login timeout")
			}
		default:
		}
		if n == 0 {
			continue
		}
		pkt := buf[:n]
		switch {
		case bytes.HasPrefix(pkt, []byte("DMRD")):
			if p, err := Unmarshal(pkt); err == nil {
				select {
				case c.rx <- p:
				default:
				}
			}
		case bytes.HasPrefix(pkt, []byte("MSTPONG")):
			c.mu.Lock()
			c.lastPong = time.Now()
			c.mu.Unlock()
		case bytes.HasPrefix(pkt, []byte("MSTNAK")):
			return errors.New("master refused (MSTNAK)")
		case bytes.HasPrefix(pkt, []byte("MSTCL")):
			return errors.New("master closed session")
		case bytes.HasPrefix(pkt, []byte("RPTACK")):
			switch st {
			case StateLogin:
				if len(pkt) < 10 {
					return errors.New("short salt")
				}
				h := sha256.Sum256(append(append([]byte{}, pkt[6:10]...), c.cfg.Password...))
				c.setState(StateAuth)
				send([]byte("RPTK"), id, h[:])
			case StateAuth:
				c.setState(StateConfig)
				send(c.cfg.Peer.MarshalRPTC(c.cfg.ID))
			case StateConfig:
				if c.cfg.Options != "" {
					c.setState(StateOptions)
					send([]byte("RPTO"), id, []byte(c.cfg.Options))
				} else {
					c.setState(StateConnected)
				}
			case StateOptions:
				c.setState(StateConnected)
			}
			lastTx = time.Now()
		}
	}
	send([]byte("RPTCL"), id)
	return ctx.Err()
}
