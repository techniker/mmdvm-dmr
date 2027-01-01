package homebrew

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"sync"
	"time"
)

// PeerAuth returns the password for a peer ID, or false if the peer is not allowed.
type PeerAuth func(id uint32) (password string, ok bool)

// PeerInfo describes a peer known to the master.
type PeerInfo struct {
	ID          uint32
	Addr        string
	Config      PeerConfig
	Online      bool
	ConnectedAt time.Time
	LastPing    time.Time
}

type peer struct {
	info  PeerInfo
	addr  *net.UDPAddr
	stage int    // 2 authed, 3 configured
	pw    string // password of the login
}

// ServerEvent notifies about peer state changes.
type ServerEvent struct {
	Peer   PeerInfo
	Online bool
}

// Server is a Homebrew master.
type Server struct {
	auth PeerAuth
	log  *slog.Logger
	conn *net.UDPConn

	rx     chan Packet
	events chan ServerEvent

	saltKey [32]byte

	mu    sync.Mutex
	peers map[uint32]*peer
}

// saltPeriod is how long a login challenge stays valid (up to twice that).
const saltPeriod = 15 * time.Second

// salt returns the login challenge for a peer at an address. It is computed
// instead of stored: packets from strangers, whose sender address may be
// forged, neither use memory nor touch the state of a connected peer.
func (s *Server) salt(id uint32, addr *net.UDPAddr, period int64) [4]byte {
	m := hmac.New(sha256.New, s.saltKey[:])
	fmt.Fprintf(m, "%d %s %d", id, addr, period)
	return [4]byte(m.Sum(nil))
}

func currentPeriod() int64 { return time.Now().UnixNano() / int64(saltPeriod) }

// Listen opens the UDP socket.
func Listen(addr string, auth PeerAuth, log *slog.Logger) (*Server, error) {
	if log == nil {
		log = slog.Default()
	}
	ua, err := net.ResolveUDPAddr("udp", addr)
	if err != nil {
		return nil, err
	}
	conn, err := net.ListenUDP("udp", ua)
	if err != nil {
		return nil, err
	}
	s := &Server{auth: auth, log: log, conn: conn, rx: make(chan Packet, 512),
		events: make(chan ServerEvent, 64), peers: map[uint32]*peer{}}
	_, _ = rand.Read(s.saltKey[:])
	return s, nil
}

// RX delivers DMRD packets from authenticated peers.
func (s *Server) RX() <-chan Packet { return s.rx }

// Events delivers peer online/offline changes.
func (s *Server) Events() <-chan ServerEvent { return s.events }

// Peers lists all peers seen.
func (s *Server) Peers() []PeerInfo {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]PeerInfo, 0, len(s.peers))
	for _, p := range s.peers {
		out = append(out, p.info)
	}
	return out
}

// Send delivers a DMRD packet to one peer.
func (s *Server) Send(peerID uint32, p Packet) error {
	s.mu.Lock()
	pe, ok := s.peers[peerID]
	var addr *net.UDPAddr
	if ok && pe.info.Online {
		addr = pe.addr
	}
	s.mu.Unlock()
	if addr == nil {
		return errors.New("peer offline")
	}
	p.PeerID = peerID
	_, err := s.conn.WriteToUDP(p.Marshal(), addr)
	return err
}

// Close shuts the socket.
func (s *Server) Close() error { return s.conn.Close() }

func (s *Server) emit(p *peer, online bool) {
	select {
	case s.events <- ServerEvent{Peer: p.info, Online: online}:
	default:
	}
}

// Run serves until ctx is cancelled.
func (s *Server) Run(ctx context.Context) error {
	go func() { <-ctx.Done(); s.conn.Close() }()
	go s.reaper(ctx)
	buf := make([]byte, 1500)
	for {
		n, addr, err := s.conn.ReadFromUDP(buf)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		s.handle(buf[:n], addr)
	}
}

func (s *Server) reaper(ctx context.Context) {
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.mu.Lock()
			for _, p := range s.peers {
				if p.stage >= 2 && !s.stillAllowed(p) { // does not wait for a ping
					continue
				}
				if p.info.Online && time.Since(p.info.LastPing) > 60*time.Second {
					p.info.Online = false
					p.stage = 0
					s.log.Info("peer timed out", "id", p.info.ID)
					s.emit(p, false)
				}
			}
			s.mu.Unlock()
		}
	}
}

// stillAllowed logs a peer out if it was removed or its password changed since
// its login. s.mu is held.
func (s *Server) stillAllowed(p *peer) bool {
	if pw, ok := s.auth(p.info.ID); ok && pw == p.pw {
		return true
	}
	s.log.Info("peer has to log in again", "id", p.info.ID)
	p.stage = 0
	if p.info.Online {
		p.info.Online = false
		s.emit(p, false)
	}
	return false
}

func (s *Server) reply(addr *net.UDPAddr, parts ...[]byte) {
	_, _ = s.conn.WriteToUDP(bytes.Join(parts, nil), addr)
}

func sameAddr(a, b *net.UDPAddr) bool {
	return a != nil && b != nil && a.Port == b.Port && a.IP.Equal(b.IP)
}

func (s *Server) handle(pkt []byte, addr *net.UDPAddr) {
	idOf := func(off int) (uint32, []byte, bool) {
		if len(pkt) < off+4 {
			return 0, nil, false
		}
		return binary.BigEndian.Uint32(pkt[off:]), pkt[off : off+4], true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case bytes.HasPrefix(pkt, []byte("DMRD")):
		p, err := Unmarshal(pkt)
		if err != nil {
			return
		}
		pe, ok := s.peers[p.PeerID]
		if !ok || pe.stage != 3 || !sameAddr(pe.addr, addr) {
			return
		}
		select {
		case s.rx <- p:
		default:
			s.log.Warn("homebrew rx queue full")
		}
	case bytes.HasPrefix(pkt, []byte("RPTL")):
		id, raw, ok := idOf(4)
		if !ok {
			return
		}
		if _, allowed := s.auth(id); !allowed {
			s.reply(addr, []byte("MSTNAK"), raw)
			return
		}
		salt := s.salt(id, addr, currentPeriod())
		s.reply(addr, []byte("RPTACK"), salt[:])
	case bytes.HasPrefix(pkt, []byte("RPTK")):
		id, raw, ok := idOf(4)
		if !ok || len(pkt) < 40 {
			return
		}
		pw, valid := s.auth(id)
		if valid {
			valid = false
			for period := currentPeriod(); period >= currentPeriod()-1 && !valid; period-- {
				salt := s.salt(id, addr, period)
				want := sha256.Sum256(append(salt[:], pw...))
				valid = subtle.ConstantTimeCompare(want[:], pkt[8:40]) == 1
			}
		}
		if !valid {
			s.log.Warn("peer auth failed", "id", id, "addr", addr)
			s.reply(addr, []byte("MSTNAK"), raw)
			return
		}
		pe := s.peers[id]
		if pe == nil {
			pe = &peer{info: PeerInfo{ID: id}}
			s.peers[id] = pe
		}
		if pe.info.Online { // signed in again, perhaps from another address
			pe.info.Online = false
			s.emit(pe, false)
		}
		pe.addr = addr
		pe.pw = pw
		pe.info.Addr = addr.String()
		pe.stage = 2
		s.reply(addr, []byte("RPTACK"), raw)
	case bytes.HasPrefix(pkt, []byte("RPTC")) && len(pkt) >= 302:
		id, raw, _ := idOf(4)
		pe := s.peers[id]
		if pe == nil || pe.stage < 2 || !sameAddr(pe.addr, addr) || !s.stillAllowed(pe) {
			s.reply(addr, []byte("MSTNAK"), raw)
			return
		}
		_, cfg, err := ParseRPTC(pkt)
		if err != nil {
			s.reply(addr, []byte("MSTNAK"), raw)
			return
		}
		pe.info.Config = cfg
		pe.stage = 3
		pe.info.Online = true
		pe.info.ConnectedAt = time.Now()
		pe.info.LastPing = time.Now()
		s.log.Info("peer connected", "id", id, "callsign", cfg.Callsign, "addr", addr)
		s.reply(addr, []byte("RPTACK"), raw)
		s.emit(pe, true)
	case bytes.HasPrefix(pkt, []byte("RPTO")):
		id, raw, _ := idOf(4)
		if pe := s.peers[id]; pe != nil && pe.stage == 3 && sameAddr(pe.addr, addr) {
			s.reply(addr, []byte("RPTACK"), raw)
		}
	case bytes.HasPrefix(pkt, []byte("RPTPING")):
		id, raw, ok := idOf(7)
		if !ok {
			return
		}
		pe := s.peers[id]
		if pe == nil || pe.stage != 3 || !sameAddr(pe.addr, addr) {
			s.reply(addr, []byte("MSTNAK"), raw)
			return
		}
		if !s.stillAllowed(pe) {
			s.reply(addr, []byte("MSTNAK"), raw)
			return
		}
		pe.info.LastPing = time.Now()
		s.reply(addr, []byte("MSTPONG"), raw)
	case bytes.HasPrefix(pkt, []byte("RPTCL")):
		id, _, ok := idOf(5)
		if !ok {
			return
		}
		if pe := s.peers[id]; pe != nil && sameAddr(pe.addr, addr) {
			pe.stage = 0
			if pe.info.Online {
				pe.info.Online = false
				s.emit(pe, false)
			}
		}
	}
}
