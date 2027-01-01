// Package edge is the hotspot node: MMDVM modem, local dispatch, optional
// uplink to a hub, Wi-Fi management, OLED and LEDs.
package edge

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"

	"sixtopia.net/mmdvm-dmr/internal/announce"
	"sixtopia.net/mmdvm-dmr/internal/engine"
	"sixtopia.net/mmdvm-dmr/internal/model"
	"sixtopia.net/mmdvm-dmr/internal/mqtt"
	"sixtopia.net/mmdvm-dmr/internal/pocsag"
	"sixtopia.net/mmdvm-dmr/internal/sysutil"
)

type NodeCfg struct {
	Name        string  `json:"name"`
	Callsign    string  `json:"callsign"`
	DMRID       uint32  `json:"dmrId"`
	Latitude    float64 `json:"latitude"`
	Longitude   float64 `json:"longitude"`
	Location    string  `json:"location"`
	Description string  `json:"description"`
}

type ModemCfg struct {
	Port        string  `json:"port"`
	Speed       int     `json:"speed"`
	RXFrequency uint32  `json:"rxFrequency"`
	TXFrequency uint32  `json:"txFrequency"`
	RXOffset    int     `json:"rxOffset"`
	TXOffset    int     `json:"txOffset"`
	RFLevel     float64 `json:"rfLevel"`
	RXLevel     float64 `json:"rxLevel"`
	TXLevel     float64 `json:"txLevel"`
	ColorCode   uint8   `json:"colorCode"`
	Duplex      bool    `json:"duplex"`
	RXInvert    bool    `json:"rxInvert"`
	TXInvert    bool    `json:"txInvert"`
	PTTInvert   bool    `json:"pttInvert"`
	TXDelay     int     `json:"txDelay"`
	// TXSync selects the sync pattern of transmitted bursts on a simplex
	// board: "ms" (MS-sourced, radios in repeater mode), "direct" (direct-mode
	// TDMA sync, radios in Dual Capacity Direct Mode), "auto" (follow what the
	// radios use, learned from received bursts).
	TXSync string `json:"txSync"`
	// Slots selects the timeslots of a simplex board: "2" (default), "1" or
	// "both". Slot 1 exists only in Dual Capacity Direct Mode (radios on a
	// direct-mode channel with timeslot 1): it is always sent with the TDMA
	// direct-mode sync of slot 1, and receiving it needs hat firmware that
	// detects that sync (MMDVM_HS "-ts1" build, firmware/mmdvm_hs). With
	// "both", the two slots share the hat: one is on air at a time. A
	// duplex board always runs both slots.
	Slots string `json:"slots"`
	// ResetPin and BootPin are the BCM GPIOs wired to the hat MCU's NRST and
	// BOOT0 (MMDVM_HS hats: 21 and 20). The modem is reset through them at
	// start and whenever it stops answering. -1 disables the reset.
	ResetPin int `json:"resetPin"`
	BootPin  int `json:"bootPin"`
	// AutoTune searches the RX offset with the lowest bit error rate from
	// received calls and retunes the hat live between calls (autotune.go).
	// AutoTuneTX moves the TX offset by the same amount.
	AutoTune   bool `json:"autoTune"`
	AutoTuneTX bool `json:"autoTuneTx"`
	// POCSAG enables paging (1200 bit/s POCSAG, transmit only) on
	// POCSAGFrequency (Hz; 0 = the TX frequency). The TX offset applies.
	// While a page is sent DMR pauses for about a second or two.
	POCSAG          bool   `json:"pocsag"`
	POCSAGFrequency uint32 `json:"pocsagFrequency"`
}

// PrivacyKey is one Enhanced Privacy key. The web API never returns Key:
// it reports Set instead, and an empty Key on save keeps the stored one.
type PrivacyKey struct {
	ID   int    `json:"id"`   // key ID 1..255
	Name string `json:"name"` // label for the operators
	Key  string `json:"key"`  // 40-bit key, 10 hex digits
	Set  bool   `json:"set"`
}

// ModemProfile is a named set of RF settings the operator can switch to.
// Only the RF fields of Modem are used: port, speed and the reset GPIOs stay
// with the hardware and are kept when a profile is applied.
type ModemProfile struct {
	Name  string   `json:"name"`
	Modem ModemCfg `json:"modem"`
}

// WithRF returns m with the RF settings of p, keeping m's hardware fields.
func (m ModemCfg) WithRF(p ModemCfg) ModemCfg {
	p.Port, p.Speed, p.ResetPin, p.BootPin = m.Port, m.Speed, m.ResetPin, m.BootPin
	return p
}

type DispatchCfg struct {
	DispatcherID     uint32 `json:"dispatcherId"`
	HangTimeMs       int    `json:"hangTimeMs"`
	PTTTimeoutSec    int    `json:"pttTimeoutSec"`
	ARSEnabled       bool   `json:"arsEnabled"`
	LocatePeriodSec  int    `json:"locatePeriodSec"`
	BatteryPollMin   int    `json:"batteryPollMin"`
	DataPreambleMs   int    `json:"dataPreambleMs"`
	EmergencyAutoAck bool   `json:"emergencyAutoAck"`
	// RemoteMonitorFrame: see engine.ParseCSBKTemplate.
	RemoteMonitorFrame string `json:"remoteMonitorFrame"`
	// BasicPrivacyKey: Motorola Basic Privacy key number (1..255, 0 = off),
	// as set in the radios. Received BP calls are decrypted; with
	// BasicPrivacyTX console and announcement voice is sent encrypted.
	BasicPrivacyKey int  `json:"basicPrivacyKey"`
	BasicPrivacyTX  bool `json:"basicPrivacyTx"`
	// PrivacyKeys are Motorola Enhanced Privacy (ARC4) keys as programmed in
	// the radios, by key ID. Received calls with a known key ID are
	// decrypted. EnhancedPrivacyTxKey (a key ID, 0 = off) sends console and
	// announcement voice encrypted.
	PrivacyKeys          []PrivacyKey `json:"privacyKeys"`
	EnhancedPrivacyTxKey int          `json:"enhancedPrivacyTxKey"`
	// HomeTalkgroup is what consoles return to HomeReturnSec after a call
	// (0 = they stay on the last target).
	HomeTalkgroup uint32            `json:"homeTalkgroup"`
	HomeReturnSec int               `json:"homeReturnSec"`
	RetentionDays int               `json:"retentionDays"`
	Talkgroups    []model.Talkgroup `json:"talkgroups"`
}

type UplinkCfg struct {
	Enabled  bool   `json:"enabled"`
	Address  string `json:"address"`
	Port     int    `json:"port"`
	Password string `json:"password"`
	Options  string `json:"options"`
}

type WifiNet struct {
	SSID     string `json:"ssid"`
	PSK      string `json:"psk"`
	Priority int    `json:"priority"`
}

type WifiCfg struct {
	Networks    []WifiNet `json:"networks"`
	APSSID      string    `json:"apSsid"`
	APPSK       string    `json:"apPsk"`
	FallbackSec int       `json:"fallbackSec"`
	Country     string    `json:"country"`
}

type DisplayCfg struct {
	Enabled     bool   `json:"enabled"`
	Driver      string `json:"driver"` // ssd1306 | sh1106
	I2CBus      int    `json:"i2cBus"`
	Address     int    `json:"address"`
	Rotate      bool   `json:"rotate"`
	DimAfterSec int    `json:"dimAfterSec,omitempty"` // superseded by SleepAfterSec
	// SleepAfterSec switches the display off when the status has not changed
	// for this long (0 = never). Any new status wakes it.
	SleepAfterSec int `json:"sleepAfterSec"`
}

type LEDCfg struct {
	Enabled bool `json:"enabled"`
	Hub     int  `json:"hub"`
	RX      int  `json:"rx"`
	TX      int  `json:"tx"`
	Alarm   int  `json:"alarm"`
}

type WebCfg struct {
	PublicDashboard bool `json:"publicDashboard"`
}

// Config is the edge configuration document (docs/api.md).
type Config struct {
	Node  NodeCfg  `json:"node"`
	Modem ModemCfg `json:"modem"`
	// ModemProfiles are saved RF configurations for fast switching.
	ModemProfiles []ModemProfile  `json:"modemProfiles"`
	Dispatch      DispatchCfg     `json:"dispatch"`
	Uplink        UplinkCfg       `json:"uplink"`
	Wifi          WifiCfg         `json:"wifi"`
	Display       DisplayCfg      `json:"display"`
	LEDs          LEDCfg          `json:"leds"`
	Web           WebCfg          `json:"web"`
	Announce      announce.Config `json:"announce"`
	Analog        AnalogCfg       `json:"analog"`
	Paging        PagingCfg       `json:"paging"`
	MQTT          mqtt.Config     `json:"mqtt"`
}

// PagingCfg lists the POCSAG frequencies operators may page on and the
// known pagers (paging.go). Paging itself is switched on with modem.pocsag.
type PagingCfg struct {
	// Frequencies in Hz (the TX offset is applied); the first is the
	// default. Empty pages on the TX frequency.
	Frequencies []PagingFreq `json:"frequencies"`
	Pagers      []PagerEntry `json:"pagers"`
}

// PagingFreq is one paging channel.
type PagingFreq struct {
	Name      string `json:"name"`
	Frequency uint32 `json:"frequency"`
}

// PagerEntry is a pager in the paging address book.
type PagerEntry struct {
	Name      string `json:"name"`
	RIC       uint32 `json:"ric"`
	Kind      string `json:"kind"`      // alpha | numeric | tone
	Function  uint8  `json:"function"`  // 0..3
	Frequency uint32 `json:"frequency"` // 0 = the default paging frequency
}

// AnalogCfg connects an analog (FM) radio through a sound card: its
// speaker into the sound card input, the sound card output into its
// microphone, push-to-talk on a GPIO. It appears as a console channel like
// the DMR slots (analog.go).
type AnalogCfg struct {
	Enabled bool   `json:"enabled"`
	Name    string `json:"name"`   // channel name on the console
	Device  string `json:"device"` // ALSA device for capture and playback, e.g. plughw:1,0
	// PlaybackDevice overrides Device for the radio's microphone side.
	PlaybackDevice string `json:"playbackDevice"`
	PTTPin         int    `json:"pttPin"` // BCM GPIO keying the radio, -1 = none (radio on VOX)
	PTTInvert      bool   `json:"pttInvert"`
	// Squelch: "vox" opens on audio above VoxLevel (dBFS); "cos" follows
	// the radio's carrier/squelch output on COSPin.
	Squelch   string  `json:"squelch"`
	COSPin    int     `json:"cosPin"`
	COSInvert bool    `json:"cosInvert"`
	VoxLevel  float64 `json:"voxLevel"`
	HangMs    int     `json:"hangMs"`    // keeps a reception open through pauses
	RXGain    float64 `json:"rxGain"`    // dB on received audio
	TXGain    float64 `json:"txGain"`    // dB on audio to the radio
	TXDelayMs int     `json:"txDelayMs"` // keyed before audio starts
	TailMs    int     `json:"tailMs"`    // keyed after audio ends
	// Received analog calls are logged from RadioID to Talkgroup.
	RadioID   uint32 `json:"radioId"`
	Talkgroup uint32 `json:"talkgroup"`
}

// Defaults for a simplex MMDVM_HS hat on a Pi Zero 2 W.
func Defaults() Config {
	return Config{
		Node: NodeCfg{Name: "DMR Edge"},
		Analog: AnalogCfg{Name: "Analog", Device: "plughw:1,0", PTTPin: -1, Squelch: "vox", COSPin: -1, VoxLevel: -40,
			HangMs: 800, TXDelayMs: 150, TailMs: 250, RadioID: 1, Talkgroup: 1},
		Modem:         ModemCfg{Port: "/dev/ttyAMA0", Speed: 115200, RXFrequency: 433625000, TXFrequency: 433625000, RFLevel: 100, RXLevel: 50, TXLevel: 50, ColorCode: 1, TXInvert: true, TXDelay: 100, TXSync: "auto", Slots: "2", ResetPin: 21, BootPin: 20},
		Dispatch:      DispatchCfg{HangTimeMs: 3000, PTTTimeoutSec: 120, ARSEnabled: true, RetentionDays: 30, BatteryPollMin: 15, DataPreambleMs: 360, EmergencyAutoAck: true, HomeReturnSec: 15},
		Uplink:        UplinkCfg{Port: 62031},
		Wifi:          WifiCfg{APSSID: "DMR-Setup", FallbackSec: 30, Country: "DE"},
		Display:       DisplayCfg{Enabled: true, Driver: "ssd1306", I2CBus: 1, Address: 0x3C, SleepAfterSec: 5},
		LEDs:          LEDCfg{Enabled: false, Hub: 5, RX: 6, TX: 13, Alarm: 19},
		Web:           WebCfg{PublicDashboard: true},
		Announce:      announce.Defaults(),
		ModemProfiles: []ModemProfile{},
		MQTT:          mqtt.Defaults(),
		Paging:        PagingCfg{Frequencies: []PagingFreq{}, Pagers: []PagerEntry{}},
	}
}

// alsaDevice allows sound cards only. ALSA also has plugins that write files
// or start programs, selected by the device name.
var alsaDevice = regexp.MustCompile(`^(default|(plug)?hw:[A-Za-z0-9_,=]+)$`)

// Validate checks ranges that would otherwise fail on the modem or radio.
func (c *Config) Validate() error {
	var errs []string
	if c.Node.DMRID > 0xFFFFFF*100 { // 7-digit IDs plus 2-digit ESSID allowed
		errs = append(errs, "node.dmrId out of range")
	}
	errs = append(errs, validateModem(c.Modem, "modem")...)
	if a := c.Analog; a.Enabled {
		if strings.TrimSpace(a.Device) == "" {
			errs = append(errs, "analog.device is required")
		}
		for _, d := range []string{a.Device, a.PlaybackDevice} {
			if d != "" && !alsaDevice.MatchString(d) {
				errs = append(errs, `analog devices must be "default" or like "plughw:1,0"`)
			}
		}
		if a.Squelch != "vox" && a.Squelch != "cos" {
			errs = append(errs, `analog.squelch must be "vox" or "cos"`)
		}
		if a.Squelch == "cos" && (a.COSPin < 0 || a.COSPin > 27) {
			errs = append(errs, "analog.cosPin must be a BCM GPIO 0..27 for COS squelch")
		}
		if a.PTTPin < -1 || a.PTTPin > 27 {
			errs = append(errs, "analog.pttPin must be -1 or a BCM GPIO 0..27")
		}
		if a.PTTPin >= 0 && (a.PTTPin == c.Modem.ResetPin || a.PTTPin == c.Modem.BootPin) {
			errs = append(errs, "analog.pttPin is used by the modem reset")
		}
		if a.RadioID == 0 || a.RadioID > 0xFFFFFF || a.Talkgroup > 0xFFFFFF {
			errs = append(errs, "analog.radioId must be 1..16777215")
		}
	}
	if f := c.Dispatch.RemoteMonitorFrame; f != "" {
		if _, err := engine.ParseCSBKTemplate(f); err != nil {
			errs = append(errs, "dispatch.remoteMonitorFrame: "+err.Error())
		}
	}
	if c.Dispatch.BasicPrivacyKey < 0 || c.Dispatch.BasicPrivacyKey > 255 {
		errs = append(errs, "dispatch.basicPrivacyKey must be 0..255")
	}
	if c.Dispatch.BasicPrivacyTX && c.Dispatch.BasicPrivacyKey == 0 {
		errs = append(errs, "dispatch.basicPrivacyTx needs a basicPrivacyKey")
	}
	ids := map[int]bool{}
	for _, k := range c.Dispatch.PrivacyKeys {
		if k.ID < 1 || k.ID > 255 {
			errs = append(errs, "privacy key IDs must be 1..255")
		} else if ids[k.ID] {
			errs = append(errs, fmt.Sprintf("privacy key ID %d is used twice", k.ID))
		}
		ids[k.ID] = true
		if _, ok := parseEPKey(k.Key); !ok {
			errs = append(errs, fmt.Sprintf("privacy key ID %d: the key must be 10 hex digits (40 bits)", k.ID))
		}
	}
	if t := c.Dispatch.EnhancedPrivacyTxKey; t != 0 && !ids[t] {
		errs = append(errs, fmt.Sprintf("dispatch.enhancedPrivacyTxKey: no key with ID %d", t))
	}
	if c.Dispatch.EnhancedPrivacyTxKey != 0 && c.Dispatch.BasicPrivacyTX {
		errs = append(errs, "send with either Basic or Enhanced Privacy, not both")
	}
	names := map[string]bool{}
	for _, p := range c.ModemProfiles {
		name := strings.TrimSpace(p.Name)
		if name == "" {
			errs = append(errs, "modem profile without name")
			continue
		}
		if names[strings.ToLower(name)] {
			errs = append(errs, fmt.Sprintf("modem profile %q exists twice", name))
		}
		names[strings.ToLower(name)] = true
		errs = append(errs, validateModem(p.Modem, fmt.Sprintf("profile %q", name))...)
	}
	errs = append(errs, validatePaging(c.Paging)...)
	if c.Dispatch.DispatcherID > 0xFFFFFF {
		errs = append(errs, "dispatch.dispatcherId must be a 24-bit DMR ID")
	}
	if err := c.MQTT.Validate(); err != nil {
		errs = append(errs, err.Error())
	}
	if c.Dispatch.HomeTalkgroup > 0xFFFFFF || c.Dispatch.HomeReturnSec < 0 {
		errs = append(errs, "dispatch.homeTalkgroup must be a 24-bit ID and homeReturnSec not negative")
	}
	if c.Uplink.Enabled && (c.Uplink.Address == "" || c.Uplink.Port <= 0) {
		errs = append(errs, "uplink address and port required")
	}
	if c.Wifi.APPSK != "" && len(c.Wifi.APPSK) < 8 {
		errs = append(errs, "wifi.apPsk must have at least 8 characters")
	}
	for _, n := range c.Wifi.Networks {
		if n.SSID == "" {
			errs = append(errs, "wifi network without SSID")
		}
		if n.PSK != "" && len(n.PSK) < 8 {
			errs = append(errs, fmt.Sprintf("wifi network %q: PSK must have at least 8 characters", n.SSID))
		}
	}
	if len(errs) > 0 {
		return errors.New(strings.Join(errs, "; "))
	}
	return nil
}

func validatePaging(p PagingCfg) []string {
	var errs []string
	freqs := map[uint32]bool{}
	for _, f := range p.Frequencies {
		if f.Frequency < 100_000_000 || f.Frequency > 1_000_000_000 {
			errs = append(errs, fmt.Sprintf("paging frequency %q must be given in Hz", f.Name))
		} else if freqs[f.Frequency] {
			errs = append(errs, fmt.Sprintf("paging frequency %.4f MHz is listed twice", float64(f.Frequency)/1e6))
		}
		freqs[f.Frequency] = true
	}
	for _, pg := range p.Pagers {
		who := pg.Name
		if who == "" {
			who = fmt.Sprint(pg.RIC)
		}
		if strings.TrimSpace(pg.Name) == "" {
			errs = append(errs, fmt.Sprintf("pager %d needs a name", pg.RIC))
		}
		if pg.RIC > pocsag.MaxRIC {
			errs = append(errs, fmt.Sprintf("pager %q: RIC must be 0..%d", who, pocsag.MaxRIC))
		}
		if pg.Function > 3 {
			errs = append(errs, fmt.Sprintf("pager %q: function must be 0..3", who))
		}
		switch pg.Kind {
		case "alpha", "numeric", "tone":
		default:
			errs = append(errs, fmt.Sprintf("pager %q: type must be alpha, numeric or tone", who))
		}
		if pg.Frequency != 0 && !freqs[pg.Frequency] {
			errs = append(errs, fmt.Sprintf("pager %q: its frequency is not in the paging frequency list", who))
		}
	}
	return errs
}

func validateModem(m ModemCfg, what string) []string {
	var errs []string
	if f := m.POCSAGFrequency; f != 0 && (f < 100_000_000 || f > 1_000_000_000) {
		errs = append(errs, what+": POCSAG frequency must be given in Hz (0 = TX frequency)")
	}
	switch m.Slots {
	case "", "1", "2", "both":
	default:
		errs = append(errs, what+`: slots must be "1", "2" or "both"`)
	}
	if m.ColorCode > 15 {
		errs = append(errs, what+": color code must be 0..15")
	}
	if m.RXFrequency < 100_000_000 || m.RXFrequency > 1_000_000_000 ||
		m.TXFrequency < 100_000_000 || m.TXFrequency > 1_000_000_000 {
		errs = append(errs, what+": frequencies must be given in Hz")
	}
	for _, v := range []float64{m.RFLevel, m.RXLevel, m.TXLevel} {
		if v < 0 || v > 100 {
			errs = append(errs, what+": levels must be 0..100")
			break
		}
	}
	return errs
}

// LoadConfig reads the config file, falling back to defaults.
func LoadConfig(path string) (Config, error) {
	c := Defaults()
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	if err := json.Unmarshal(b, &c); err != nil {
		return Defaults(), fmt.Errorf("config %s: %w", path, err)
	}
	migratePaging(&c)
	return c, nil
}

// SaveConfig writes atomically.
func SaveConfig(path string, c Config) error {
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return sysutil.WriteFileAtomic(path, b, 0o600)
}

// Provision is the optional first-boot file (image/provision.schema.json).
type Provision struct {
	Config
	Admin *struct {
		Username string `json:"username"`
		Password string `json:"password"`
	} `json:"admin"`
}

// ImportProvision merges a provisioning file into the config once and removes it.
func ImportProvision(path string, cfg *Config) (*Provision, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	p := Provision{Config: *cfg}
	if err := json.Unmarshal(b, &p); err != nil {
		return nil, fmt.Errorf("provision file: %w", err)
	}
	*cfg = p.Config
	migratePaging(cfg)
	// The file holds passwords: remove it once merged.
	if err := os.Remove(path); err != nil {
		return &p, err
	}
	return &p, nil
}

// migratePaging moves the single modem.pocsagFrequency of older configs
// into the paging frequency list.
func migratePaging(c *Config) {
	if c.Paging.Frequencies == nil {
		c.Paging.Frequencies = []PagingFreq{}
	}
	if c.Paging.Pagers == nil {
		c.Paging.Pagers = []PagerEntry{}
	}
	if f := c.Modem.POCSAGFrequency; f != 0 && len(c.Paging.Frequencies) == 0 {
		c.Paging.Frequencies = append(c.Paging.Frequencies, PagingFreq{Name: "Paging", Frequency: f})
	}
	c.Modem.POCSAGFrequency = 0
}
