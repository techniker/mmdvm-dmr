package mqtt

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	paho "github.com/eclipse/paho.mqtt.golang"

	"sixtopia.net/mmdvm-dmr/internal/announce"
	"sixtopia.net/mmdvm-dmr/internal/engine"
	"sixtopia.net/mmdvm-dmr/internal/model"
	"sixtopia.net/mmdvm-dmr/internal/store"
)

// user names the bridge in the audit log and as sender of its requests.
const user = "mqtt"

// speaker is the part of the announcement service the bridge uses.
type speaker interface {
	Play(req announce.PlayRequest, user string) (announce.Playout, error)
	Active() []announce.Playout
	Stop(id string) error
	Schedule() announce.Config
}

// Status is shown on the settings page.
type Status struct {
	Enabled   bool   `json:"enabled"`
	Connected bool   `json:"connected"`
	Error     string `json:"error,omitempty"`
}

// Bridge translates between the engine and MQTT topics.
type Bridge struct {
	eng *engine.Engine
	ann speaker
	cfg func() Config
	log *slog.Logger

	speech chan struct{} // limits speech being synthesised

	mu      sync.Mutex
	base    string
	publish func(topic string, retained bool, payload []byte) // nil while offline
	refs    map[string]*request                               // open requests by message or command ID
	status  Status
}

// New creates the bridge. cfg is read continuously, so changed settings apply
// without a restart.
func New(e *engine.Engine, ann speaker, cfg func() Config, log *slog.Logger) *Bridge {
	if log == nil {
		log = slog.Default()
	}
	return &Bridge{eng: e, ann: ann, cfg: cfg, log: log, refs: map[string]*request{}, speech: make(chan struct{}, 2)}
}

// Status reports the connection.
func (b *Bridge) Status() Status {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.status
}

func (b *Bridge) setStatus(s Status) {
	b.mu.Lock()
	b.status = s
	b.mu.Unlock()
}

// Run keeps the connection according to the configuration until ctx ends.
func (b *Bridge) Run(ctx context.Context) {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for ctx.Err() == nil {
		c := b.cfg()
		if !c.Enabled || c.Validate() != nil {
			b.setStatus(Status{})
			select {
			case <-ctx.Done():
			case <-t.C:
			}
			continue
		}
		sctx, cancel := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() { b.stayConnected(sctx, c); close(done) }()
		for sctx.Err() == nil && b.cfg() == c {
			select {
			case <-ctx.Done():
			case <-t.C:
			}
		}
		cancel()
		<-done
	}
}

func (b *Bridge) stayConnected(ctx context.Context, c Config) {
	wait := 2 * time.Second
	last := ""
	b.setStatus(Status{Enabled: true})
	for ctx.Err() == nil {
		up := time.Now()
		err := b.session(ctx, c)
		if ctx.Err() != nil {
			return
		}
		if time.Since(up) > time.Minute {
			wait, last = 2*time.Second, ""
		}
		msg := "connection closed"
		if err != nil {
			msg = err.Error()
		}
		b.setStatus(Status{Enabled: true, Error: msg})
		if msg != last { // once per cause, not every minute
			b.log.Warn("mqtt offline", "err", msg)
			last = msg
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		wait = min(2*wait, time.Minute)
	}
}

type inbound struct {
	topic   string
	payload []byte
}

// session is one connection to the broker.
func (b *Bridge) session(ctx context.Context, c Config) error {
	u, err := brokerURL(c.Broker)
	if err != nil {
		return err
	}
	base := c.base()
	in := make(chan inbound, 64)
	lost := make(chan error, 1)
	o := paho.NewClientOptions().AddBroker(u.String()).SetClientID("dmr-"+store.NewID()[:8]).
		SetUsername(c.Username).SetPassword(c.Password).
		// Requests sent while the node was away are dropped by the broker: a
		// text or an alert must not go on air hours later.
		SetCleanSession(true).SetAutoReconnect(false).SetConnectRetry(false).
		SetConnectTimeout(10*time.Second).SetWriteTimeout(10*time.Second).SetKeepAlive(30*time.Second).
		SetWill(base+"/status", "offline", 1, true).
		SetConnectionLostHandler(func(_ paho.Client, err error) { lost <- err })
	if c.TLSInsecure {
		o.SetTLSConfig(&tls.Config{InsecureSkipVerify: true}) // chosen by the administrator
	}
	cl := paho.NewClient(o)
	if err := finish(ctx, cl.Connect()); err != nil {
		cl.Disconnect(0)
		return err
	}
	defer cl.Disconnect(250)
	ev := b.eng.Subscribe()
	defer b.eng.Unsubscribe(ev)

	filters := map[string]byte{base + "/radio/+/send/+": 1, base + "/radio/+/get": 1, base + "/talkgroup/+/send/+": 1, base + "/speech/stop": 1}
	tok := cl.SubscribeMultiple(filters, func(_ paho.Client, m paho.Message) {
		if m.Retained() {
			b.log.Warn("mqtt request ignored: it is retained on the broker", "topic", m.Topic())
			return
		}
		select {
		case in <- inbound{m.Topic(), m.Payload()}:
		default:
			b.log.Warn("mqtt request dropped: too many at once", "topic", m.Topic())
		}
	})
	if err := finish(ctx, tok); err != nil {
		return fmt.Errorf("subscribe: %w", err)
	}
	for topic, code := range tok.(*paho.SubscribeToken).Result() {
		if code == 0x80 {
			return fmt.Errorf("the broker does not allow reading %s", topic)
		}
	}

	b.attach(base, func(topic string, retained bool, payload []byte) { cl.Publish(topic, 1, retained, payload) })
	defer b.attach(base, nil)
	b.setStatus(Status{Enabled: true, Connected: true})
	b.log.Info("mqtt connected", "broker", u.Host, "topic", base)
	b.snapshot()

	// Radios deleted while the broker was out of reach still have their last
	// state there: read back what is retained and clear what is gone.
	var old struct {
		sync.Mutex
		topics []string
	}
	own := []string{base + "/radio/+/state", base + "/radio/+/call", base + "/radio/+/emergency"}
	cl.SubscribeMultiple(map[string]byte{own[0]: 1, own[1]: 1, own[2]: 1}, func(_ paho.Client, m paho.Message) {
		if m.Retained() && len(m.Payload()) > 0 {
			old.Lock()
			old.topics = append(old.topics, strings.TrimPrefix(m.Topic(), base+"/"))
			old.Unlock()
		}
	})
	readBack := time.After(5 * time.Second)
	for {
		select {
		case <-ctx.Done():
			if n := b.cfg(); !n.Enabled || n.Broker != c.Broker || n.base() != base {
				b.clearRadios() // nothing would update or delete it any more
			}
			// Leaving in good order: the broker does not send the will.
			cl.Publish(base+"/status", 1, true, "offline").WaitTimeout(2 * time.Second)
			return nil
		case err := <-lost:
			return err
		case <-readBack:
			cl.Unsubscribe(own...)
			old.Lock()
			b.clearUnknown(old.topics)
			old.Unlock()
		case m := <-in:
			b.handle(m.topic, m.payload)
		case e, ok := <-ev:
			if !ok {
				return nil
			}
			b.event(e)
		}
	}
}

func finish(ctx context.Context, t paho.Token) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.Done():
		return t.Error()
	case <-time.After(20 * time.Second):
		return fmt.Errorf("no answer from the broker")
	}
}

func (b *Bridge) attach(base string, pub func(string, bool, []byte)) {
	b.mu.Lock()
	b.base, b.publish = base, pub
	if pub == nil {
		// Progress is not followed while offline: requests left here would
		// never be closed and count as open for good.
		clear(b.refs)
	}
	b.mu.Unlock()
}

// send publishes below the base topic; v is sent as JSON, a string as it is,
// nil clears a retained topic.
func (b *Bridge) send(topic string, retained bool, v any) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.sendLocked(topic, retained, v)
}

func (b *Bridge) sendLocked(topic string, retained bool, v any) {
	if b.publish == nil {
		return
	}
	var p []byte
	switch v := v.(type) {
	case nil:
	case string:
		p = []byte(v)
	default:
		p, _ = json.Marshal(v)
	}
	b.publish(b.base+"/"+topic, retained, p)
}

func radioTopic(id uint32, sub string) string { return fmt.Sprintf("radio/%d/%s", id, sub) }

// snapshot publishes everything that is known when a connection is made.
func (b *Bridge) snapshot() {
	b.send("status", true, "online")
	subs, err := b.eng.Store().Subscribers()
	if err != nil {
		b.log.Error("mqtt snapshot", "err", err)
	}
	for _, s := range subs {
		b.send(radioTopic(s.ID, "state"), true, s)
	}
	// Newest first; one that was cleared while offline replaces the old state.
	ems, _ := b.eng.Emergencies(false)
	seen := map[uint32]bool{}
	for _, em := range ems {
		if _, known := b.eng.Store().Subscriber(em.Radio); known && !seen[em.Radio] {
			seen[em.Radio] = true
			b.send(radioTopic(em.Radio, "emergency"), true, em)
		}
	}
}

// event forwards what happened on the radio side. Remote monitor calls are
// for administrators at the console and never leave the node.
func (b *Bridge) event(ev model.Event) {
	switch d := ev.Data.(type) {
	case model.Subscriber:
		b.send(radioTopic(d.ID, "state"), true, d)
	case model.Position:
		// Positions update the directory without a subscriber event.
		if s, ok := b.eng.Store().Subscriber(d.ID); ok {
			s.Position = &d
			b.send(radioTopic(d.ID, "state"), true, s)
		}
	case model.Emergency:
		b.send(radioTopic(d.Radio, "emergency"), true, d)
	case model.Message:
		if d.Direction == "in" {
			what := "message"
			if d.Kind == "alert" {
				what = "alert"
			}
			b.send(radioTopic(d.Src, what), false, d)
			return
		}
		b.progress(d.ID, d.State, nil, d.State == "delivered" || d.State == "failed")
	case model.Command:
		b.progress(d.ID, d.State, d.Result, d.State != "pending" && d.State != "sent")
	case model.Call:
		if ev.Type == "call_end" && !d.Restricted && d.Origin != "dispatcher" {
			b.send(radioTopic(d.Src, "call"), true, d)
		}
	case []uint32:
		if ev.Type == "subscribers_deleted" {
			for _, id := range d {
				b.clearRadio(id)
			}
		}
	}
}

// clearRadio removes what is retained about a radio.
func (b *Bridge) clearRadio(id uint32) {
	for _, sub := range []string{"state", "call", "emergency"} {
		b.send(radioTopic(id, sub), true, nil)
	}
}

func (b *Bridge) clearRadios() {
	subs, _ := b.eng.Store().Subscribers()
	for _, s := range subs {
		b.clearRadio(s.ID)
	}
}

// clearUnknown clears the retained topics of radios not in the directory.
func (b *Bridge) clearUnknown(topics []string) {
	for _, t := range topics {
		var id uint32
		if _, err := fmt.Sscanf(t, "radio/%d/", &id); err != nil {
			continue
		}
		if _, ok := b.eng.Store().Subscriber(id); !ok {
			b.send(t, true, nil)
		}
	}
}
