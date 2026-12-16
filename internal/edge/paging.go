package edge

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"sixtopia.net/mmdvm-dmr/internal/pocsag"
	"sixtopia.net/mmdvm-dmr/internal/store"
)

// POCSAG paging: pages are encoded here and sent by the hat on the POCSAG
// frequency between DMR traffic (the hat has one transmitter).

// PageRecord is a sent (or failed) page, for the paging view.
type PageRecord struct {
	ID       string    `json:"id"`
	At       time.Time `json:"at"`
	RIC      uint32    `json:"ric"`
	Kind     string    `json:"kind"`
	Function uint8     `json:"function"`
	Text     string    `json:"text"`
	User     string    `json:"user"`
	Status   string    `json:"status"` // sent | failed
	Error    string    `json:"error,omitempty"`
	Batches  int       `json:"batches"`
	// Frequency the page went out on (Hz, before the TX offset) and the
	// pager it was addressed to, if from the address book.
	Frequency uint32 `json:"frequency"`
	FreqName  string `json:"freqName,omitempty"`
	Pager     string `json:"pager,omitempty"`
}

// PageRequest is a page to send. Frequency 0 means the default paging
// frequency; any other must be in the configured list.
type PageRequest struct {
	RIC       uint32 `json:"ric"`
	Kind      string `json:"kind"`
	Function  uint8  `json:"function"`
	Text      string `json:"text"`
	Frequency uint32 `json:"frequency"`
}

// PagingSetup is what operators choose from when paging.
type PagingSetup struct {
	Enabled     bool         `json:"enabled"`
	Frequencies []PagingFreq `json:"frequencies"` // the first is the default
	Pagers      []PagerEntry `json:"pagers"`
}

// defaultPagingFreq is the frequency pages go out on unless one is chosen.
func defaultPagingFreq(cfg Config) uint32 {
	if len(cfg.Paging.Frequencies) > 0 {
		return cfg.Paging.Frequencies[0].Frequency
	}
	return cfg.Modem.TXFrequency
}

// pagingFreqs lists the frequencies offered to operators: the configured
// ones, or the TX frequency when none is configured.
func pagingFreqs(cfg Config) []PagingFreq {
	if len(cfg.Paging.Frequencies) > 0 {
		return append([]PagingFreq{}, cfg.Paging.Frequencies...)
	}
	return []PagingFreq{{Name: "TX frequency", Frequency: cfg.Modem.TXFrequency}}
}

// PagingSetup returns the frequencies and pagers for the paging view.
func (n *Node) PagingSetup() PagingSetup {
	n.mu.Lock()
	cfg := n.cfg
	n.mu.Unlock()
	return PagingSetup{Enabled: cfg.Modem.POCSAG, Frequencies: pagingFreqs(cfg), Pagers: append([]PagerEntry{}, cfg.Paging.Pagers...)}
}

type pager struct {
	send sync.Mutex // one page on air at a time
	mu   sync.Mutex
	log  []PageRecord // newest first, at most 100
}

// SendPage encodes a page and transmits it once the DMR channels are quiet.
func (n *Node) SendPage(req PageRequest, user string) (PageRecord, error) {
	n.mu.Lock()
	cfg := n.cfg
	n.mu.Unlock()
	rec := PageRecord{ID: store.NewID(), At: time.Now().UTC(), RIC: req.RIC, Kind: req.Kind, Function: req.Function,
		Text: strings.TrimSpace(req.Text), User: user}
	if !cfg.Modem.POCSAG {
		return rec, errors.New("paging (POCSAG) is not enabled in the modem settings")
	}
	freq := req.Frequency
	if freq == 0 {
		freq = defaultPagingFreq(cfg)
	}
	for _, f := range pagingFreqs(cfg) {
		if f.Frequency == freq {
			rec.Frequency, rec.FreqName = f.Frequency, f.Name
		}
	}
	if rec.Frequency == 0 {
		return rec, fmt.Errorf("%.4f MHz is not a configured paging frequency", float64(freq)/1e6)
	}
	for _, p := range cfg.Paging.Pagers {
		if p.RIC == req.RIC {
			rec.Pager = p.Name
			break
		}
	}
	k := pocsag.Kind(req.Kind)
	if k == pocsag.Tone {
		rec.Text = ""
	}
	batches, err := pocsag.Encode([]pocsag.Page{{RIC: req.RIC, Function: req.Function, Kind: k, Text: rec.Text}})
	if err != nil {
		return rec, err
	}
	rec.Batches = len(batches)
	n.paging.send.Lock()
	defer n.paging.send.Unlock()
	err = n.pageOnAir(cfg.Modem, batches, uint32(int(freq)+cfg.Modem.TXOffset))
	rec.Status = "sent"
	if err != nil {
		rec.Status, rec.Error = "failed", err.Error()
		n.log.Warn("page failed", "ric", req.RIC, "freq", freq, "err", err)
	} else {
		n.log.Info("page sent", "ric", req.RIC, "freq", freq, "kind", req.Kind, "function", req.Function, "chars", len(rec.Text), "batches", len(batches), "user", user)
	}
	n.paging.mu.Lock()
	n.paging.log = append([]PageRecord{rec}, n.paging.log...)
	if len(n.paging.log) > 100 {
		n.paging.log = n.paging.log[:100]
	}
	n.paging.mu.Unlock()
	return rec, err
}

func (n *Node) pageOnAir(cfg ModemCfg, batches [][pocsag.BatchBytes]byte, freq uint32) error {
	deadline := time.Now().Add(30 * time.Second)
	for {
		m := n.modem.Load()
		if m == nil {
			return errors.New("the modem is offline")
		}
		if n.tuneQuiet(cfg) && m.QueueLen(1) == 0 && m.QueueLen(2) == 0 {
			return m.SendPOCSAG(batches, freq)
		}
		if time.Now().After(deadline) {
			return errors.New("the channel stayed busy for 30 s")
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// Pages returns the recent pages, newest first.
func (n *Node) Pages() []PageRecord {
	n.paging.mu.Lock()
	defer n.paging.mu.Unlock()
	return append([]PageRecord{}, n.paging.log...)
}

// PageSend, PageList and PageSetup serve the web API.
func (n *Node) PageSend(ric uint32, kind string, function uint8, text string, freq uint32, user string) (any, error) {
	return n.SendPage(PageRequest{RIC: ric, Kind: kind, Function: function, Text: text, Frequency: freq}, user)
}

func (n *Node) PageList() any { return n.Pages() }

func (n *Node) PageSetup() any { return n.PagingSetup() }
