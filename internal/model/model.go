// Package model holds the objects shared by the engine, storage and API.
// JSON shapes follow docs/api.md.
package model

import "time"

type CallInfo struct {
	CallID      string    `json:"callId"`
	Src         uint32    `json:"src"`
	SrcCallsign string    `json:"srcCallsign,omitempty"`
	Dst         uint32    `json:"dst"`
	Type        string    `json:"type"`
	Emergency   bool      `json:"emergency"`
	Start       time.Time `json:"start"`
	TalkerAlias string    `json:"talkerAlias,omitempty"`
	Restricted  bool      `json:"restricted,omitempty"`
}

type Channel struct {
	ID     string    `json:"id"`
	Idx    int       `json:"idx"`
	Name   string    `json:"name"`
	Node   string    `json:"node"`
	Slot   uint8     `json:"slot"`
	State  string    `json:"state"` // idle|rx|tx|hang
	Owner  string    `json:"owner,omitempty"`
	Call   *CallInfo `json:"call,omitempty"`
	RSSI   *float64  `json:"rssi,omitempty"`
	BER    *float64  `json:"ber,omitempty"`
	Online bool      `json:"online"`
}

type Position struct {
	ID        uint32    `json:"id"`
	TS        time.Time `json:"ts"`
	Lat       float64   `json:"lat"`
	Lon       float64   `json:"lon"`
	Alt       *float64  `json:"alt,omitempty"`
	SpeedKmh  *float64  `json:"speedKmh,omitempty"`
	Heading   *float64  `json:"heading,omitempty"`
	AccuracyM *float64  `json:"accuracyM,omitempty"`
	Source    string    `json:"source"`
}

type Battery struct {
	Percent *int      `json:"percent,omitempty"`
	Voltage *float64  `json:"voltage,omitempty"`
	TempC   *float64  `json:"tempC,omitempty"`
	Status  string    `json:"status,omitempty"` // ok, in charger, non-IMPRES battery, ...
	Serial  string    `json:"serial,omitempty"`
	TS      time.Time `json:"ts"`
}

type Call struct {
	ID          string     `json:"id"`
	Channel     string     `json:"channel"`
	Slot        uint8      `json:"slot"`
	Src         uint32     `json:"src"`
	SrcCallsign string     `json:"srcCallsign,omitempty"`
	SrcName     string     `json:"srcName,omitempty"`
	Dst         uint32     `json:"dst"`
	DstName     string     `json:"dstName,omitempty"`
	Type        string     `json:"type"`
	Emergency   bool       `json:"emergency"`
	Start       time.Time  `json:"start"`
	End         *time.Time `json:"end,omitempty"`
	DurationMs  int64      `json:"durationMs"`
	BER         *float64   `json:"ber,omitempty"`
	RSSI        *float64   `json:"rssi,omitempty"`
	TalkerAlias string     `json:"talkerAlias,omitempty"`
	Position    *LatLon    `json:"position,omitempty"`
	Origin      string     `json:"origin"`
	Dispatcher  string     `json:"dispatcher,omitempty"`
	Tags        []string   `json:"tags"`
	Notes       string     `json:"notes,omitempty"`
	HasAudio    bool       `json:"hasAudio"`
	Restricted  bool       `json:"restricted,omitempty"` // remote monitor call: administrators only
	Frames      int        `json:"-"`
	AudioPath   string     `json:"-"`
}

type LatLon struct {
	Lat float64   `json:"lat"`
	Lon float64   `json:"lon"`
	TS  time.Time `json:"ts"`
}

type Subscriber struct {
	ID          uint32     `json:"id"`
	Callsign    string     `json:"callsign,omitempty"`
	Name        string     `json:"name,omitempty"`
	Unit        string     `json:"unit,omitempty"`
	Notes       string     `json:"notes,omitempty"`
	Vendor      string     `json:"vendor,omitempty"`
	Online      bool       `json:"online"`
	LastSeen    *time.Time `json:"lastSeen,omitempty"`
	LastChannel string     `json:"lastChannel,omitempty"`
	Position    *Position  `json:"position,omitempty"`
	Battery     *Battery   `json:"battery,omitempty"`
	Inhibited   bool       `json:"inhibited,omitempty"` // the radio confirmed being disabled over the air
}

type Message struct {
	ID         string    `json:"id"`
	Kind       string    `json:"kind,omitempty"` // "" text, "alert" call alert
	Direction  string    `json:"direction"`      // in|out
	Src        uint32    `json:"src"`
	Dst        uint32    `json:"dst"`
	Group      bool      `json:"group"`
	Text       string    `json:"text"`
	State      string    `json:"state"` // queued|sent|delivered|failed|received
	Attempts   int       `json:"attempts"`
	TS         time.Time `json:"ts"`
	Updated    time.Time `json:"updated"`
	Dispatcher string    `json:"dispatcher,omitempty"`
	Channel    string    `json:"channel,omitempty"`
}

type Emergency struct {
	ID        string     `json:"id"`
	Radio     uint32     `json:"radio"`
	Callsign  string     `json:"callsign,omitempty"`
	Channel   string     `json:"channel"`
	State     string     `json:"state"` // active|acked|cleared
	Kind      string     `json:"kind"`  // alarm|call
	Started   time.Time  `json:"started"`
	AckedAt   *time.Time `json:"ackedAt,omitempty"`
	AckedBy   string     `json:"ackedBy,omitempty"`
	ClearedAt *time.Time `json:"clearedAt,omitempty"`
	ClearedBy string     `json:"clearedBy,omitempty"`
	Position  *Position  `json:"position,omitempty"`
}

type Command struct {
	ID         string         `json:"id"`
	Type       string         `json:"type"` // radio_check|locate|locate_periodic|locate_stop|battery|call_alert|inhibit|uninhibit|remote_monitor
	Target     uint32         `json:"target"`
	State      string         `json:"state"` // pending|sent|acked|failed|timeout
	Result     any            `json:"result,omitempty"`
	Params     map[string]any `json:"params,omitempty"`
	TS         time.Time      `json:"ts"`
	Updated    time.Time      `json:"updated"`
	Dispatcher string         `json:"dispatcher"`
	Channel    string         `json:"-"`
}

type Talkgroup struct {
	ID        uint32 `json:"id"`
	Name      string `json:"name"`
	Slot      uint8  `json:"slot,omitempty"`
	Monitored bool   `json:"monitored"`
}

type Peer struct {
	ID             uint32     `json:"id"`
	Callsign       string     `json:"callsign"`
	Name           string     `json:"name,omitempty"`
	Address        string     `json:"address"`
	Online         bool       `json:"online"`
	ConnectedSince *time.Time `json:"connectedSince,omitempty"`
	RXFreq         uint32     `json:"rxFreq"`
	TXFreq         uint32     `json:"txFreq"`
	Slots          string     `json:"slots"`
	Software       string     `json:"software"`
	LastPing       *time.Time `json:"lastPing,omitempty"`
	Location       string     `json:"location,omitempty"`
	Lat            float64    `json:"lat,omitempty"`
	Lon            float64    `json:"lon,omitempty"`
}

type User struct {
	Username string `json:"username"`
	Role     string `json:"role"`
	// MustChangePassword is set while the account still has the factory
	// password of a fresh image; nothing else is allowed until it is changed.
	MustChangePassword bool `json:"mustChangePassword,omitempty"`
}

// Event is pushed to WebSocket clients.
type Event struct {
	Type string `json:"type"`
	Data any    `json:"data"`
}

// RoleRank orders roles for permission checks.
func RoleRank(r string) int {
	switch r {
	case "admin":
		return 3
	case "dispatcher":
		return 2
	case "viewer":
		return 1
	}
	return 0
}
