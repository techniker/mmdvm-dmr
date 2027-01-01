// Package pair connects a hotspot to a hub with a short code: the hub shows
// the code, the hotspot sends it over HTTPS and gets a password of its own.
package pair

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Valid is how long a pairing code can be used.
const Valid = 10 * time.Minute

// alphabet has 32 characters and none that are easily confused (0/O, 1/I).
const alphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"

// NewCode returns a random code such as K7QM-4XPD (40 bits).
func NewCode() string {
	s := random(8)
	return s[:4] + "-" + s[4:]
}

// NewPassword returns a random password (120 bits).
func NewPassword() string { return random(24) }

func random(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	for i := range b {
		b[i] = alphabet[b[i]&31]
	}
	return string(b)
}

// Equal compares a typed code with the real one. Case, spaces and hyphens do
// not matter. An empty code equals nothing.
func Equal(typed, code string) bool {
	norm := strings.NewReplacer("-", "", " ", "")
	a, b := strings.ToUpper(norm.Replace(typed)), norm.Replace(code)
	return b != "" && subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

// Request is what a hotspot sends to POST /api/pair.
type Request struct {
	Code     string `json:"code"`
	ID       uint32 `json:"id"`
	Callsign string `json:"callsign"`
}

// Reply is the answer of the hub. An empty address means the one the hotspot
// used for the request.
type Reply struct {
	Name     string `json:"name"`
	Address  string `json:"address,omitempty"`
	Port     int    `json:"port"`
	Password string `json:"password"`
}

// Paired names the hotspot that used a code.
type Paired struct {
	ID   uint32 `json:"id"`
	Name string `json:"name"`
}

// Status is the state of pairing as administrators see it.
type Status struct {
	Code    string     `json:"code,omitempty"`
	Expires *time.Time `json:"expires,omitempty"`
	Paired  *Paired    `json:"paired,omitempty"` // who used the last code
}

// Offer holds the one code that is valid at a time.
type Offer struct {
	mu      sync.Mutex
	code    string
	expires time.Time
	paired  *Paired
}

// Start makes a new code; an earlier one is no longer valid.
func (o *Offer) Start() Status {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.code, o.expires, o.paired = NewCode(), time.Now().Add(Valid), nil
	return o.status()
}

// Cancel withdraws the code.
func (o *Offer) Cancel() {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.code, o.paired = "", nil
}

// Status returns the valid code, if any.
func (o *Offer) Status() Status {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.status()
}

func (o *Offer) status() Status {
	if o.code != "" && !time.Now().Before(o.expires) {
		o.code = ""
	}
	s := Status{Code: o.code, Paired: o.paired}
	if o.code != "" {
		t := o.expires
		s.Expires = &t
	}
	return s
}

// ErrCode is returned for a wrong, used or expired code.
var ErrCode = errors.New("the code is wrong or has expired")

// Use runs add if the code is valid. The code is used up when add succeeds.
func (o *Offer) Use(typed string, add func() (Paired, error)) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if !Equal(typed, o.status().Code) {
		return ErrCode
	}
	p, err := add()
	if err != nil {
		return err
	}
	o.code, o.paired = "", &p
	return nil
}

var hostRE = regexp.MustCompile(`^([A-Za-z0-9]([A-Za-z0-9._-]{0,251}[A-Za-z0-9])?|\[[0-9A-Fa-f:.]+\])$`)

// SplitAddress separates "host" or "host:port"; port is 0 if there is none.
func SplitAddress(s string) (host string, port int, err error) {
	host = s
	if h, p, e := net.SplitHostPort(s); e == nil {
		if port, e = strconv.Atoi(p); e != nil || port < 1 || port > 65535 {
			return "", 0, fmt.Errorf("invalid port in %q", s)
		}
		host = h
	}
	if ip := net.ParseIP(host); ip != nil && ip.To4() == nil {
		host = "[" + host + "]"
	}
	if !hostRE.MatchString(host) {
		return "", 0, fmt.Errorf("%q is not a host name or address", s)
	}
	return host, port, nil
}

// Ask sends the code to a hub and returns what the hotspot needs to connect.
// address is the address of the hub's web page, with or without https://.
func Ask(ctx context.Context, client *http.Client, address string, req Request) (Reply, error) {
	var rep Reply
	address = strings.TrimSpace(address)
	if strings.HasPrefix(strings.ToLower(address), "http://") {
		return rep, errors.New("pairing needs HTTPS: enter the address of the hub without http://")
	}
	if u, err := url.Parse(address); err == nil && strings.EqualFold(u.Scheme, "https") {
		address = u.Host
	}
	host, port, err := SplitAddress(strings.TrimSuffix(address, "/"))
	if err != nil {
		return rep, err
	}
	target := "https://" + host
	if port != 0 {
		target += ":" + strconv.Itoa(port)
	}
	if client == nil {
		client = &http.Client{}
	}
	cl := *client
	// A redirect could carry the code to another server.
	cl.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	b, _ := json.Marshal(req)
	hr, err := http.NewRequestWithContext(ctx, http.MethodPost, target+"/api/pair", bytes.NewReader(b))
	if err != nil {
		return rep, err
	}
	hr.Header.Set("Content-Type", "application/json")
	res, err := cl.Do(hr)
	if err != nil {
		return rep, explain(err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, 16<<10))
	if err != nil {
		return rep, explain(err)
	}
	if res.StatusCode != http.StatusOK {
		var e struct{ Error string }
		if json.Unmarshal(body, &e) == nil && e.Error != "" && len(e.Error) < 300 && res.StatusCode != http.StatusNotFound {
			return rep, fmt.Errorf("the hub refused: %s", e.Error)
		}
		return rep, fmt.Errorf("no hub that supports pairing at this address (HTTP %d)", res.StatusCode)
	}
	if err := json.Unmarshal(body, &rep); err != nil {
		return rep, errors.New("no hub that supports pairing at this address")
	}
	if rep.Address == "" {
		rep.Address = host
	}
	if h, p, err := SplitAddress(rep.Address); err != nil || p != 0 {
		return rep, errors.New("the hub sent an invalid address")
	} else {
		rep.Address = h
	}
	if rep.Port < 1 || rep.Port > 65535 || len(rep.Password) < 16 || len(rep.Password) > 200 {
		return rep, errors.New("the hub sent an invalid answer")
	}
	return rep, nil
}

func explain(err error) error {
	var unknown x509.UnknownAuthorityError
	var host x509.HostnameError
	var invalid x509.CertificateInvalidError
	var verify *tls.CertificateVerificationError
	var dns *net.DNSError
	switch {
	case errors.As(err, &invalid) && invalid.Reason == x509.Expired:
		return errors.New("the certificate of the hub is expired or not valid yet; also check the clock of this hotspot")
	case errors.As(err, &unknown), errors.As(err, &host), errors.As(err, &verify):
		return errors.New("the hub has no valid certificate for this address; use its domain name or enter the settings by hand")
	case errors.As(err, &dns):
		return errors.New("the address of the hub was not found")
	case errors.Is(err, context.DeadlineExceeded):
		return errors.New("the hub did not answer in time")
	}
	return fmt.Errorf("the hub cannot be reached: %w", err)
}
