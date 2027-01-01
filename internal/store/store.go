// Package store persists the dispatch state in SQLite (WAL mode).
package store

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/crypto/bcrypt"
	_ "modernc.org/sqlite"

	"sixtopia.net/mmdvm-dmr/internal/model"
)

// Store wraps the database and the recordings directory.
type Store struct {
	db     *sql.DB
	dir    string
	recDir string
	mu     sync.Mutex

	// factoryLogin mirrors the kv flag of the same name: the default account
	// exists and its password was never changed.
	factoryLogin atomic.Bool
}

// Factory login of a fresh device image (see EnsureDefaultLogin).
const (
	DefaultUser     = "admin"
	DefaultPassword = "admin"
	factoryLoginKey = "factory_login"
)

const schema = `
CREATE TABLE IF NOT EXISTS kv (k TEXT PRIMARY KEY, v TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS users (username TEXT PRIMARY KEY, hash TEXT NOT NULL, role TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS sessions (id TEXT PRIMARY KEY, username TEXT NOT NULL, expires INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS subscribers (id INTEGER PRIMARY KEY, callsign TEXT, name TEXT, unit TEXT, notes TEXT,
  vendor TEXT, online INTEGER DEFAULT 0, last_seen INTEGER, last_channel TEXT,
  pos_json TEXT, battery_json TEXT, inhibited INTEGER DEFAULT 0);
CREATE TABLE IF NOT EXISTS calls (id TEXT PRIMARY KEY, channel TEXT, slot INTEGER, src INTEGER, dst INTEGER,
  type TEXT, emergency INTEGER, start INTEGER, end INTEGER, duration_ms INTEGER, ber REAL, rssi REAL,
  talker_alias TEXT, pos_json TEXT, origin TEXT, dispatcher TEXT, tags TEXT DEFAULT '[]', notes TEXT,
  frames INTEGER DEFAULT 0, audio_path TEXT, restricted INTEGER DEFAULT 0);
CREATE INDEX IF NOT EXISTS calls_start ON calls(start);
CREATE INDEX IF NOT EXISTS calls_src ON calls(src);
CREATE INDEX IF NOT EXISTS calls_dst ON calls(dst);
CREATE TABLE IF NOT EXISTS positions (id INTEGER, ts INTEGER, lat REAL, lon REAL, json TEXT);
CREATE INDEX IF NOT EXISTS positions_id_ts ON positions(id, ts);
CREATE TABLE IF NOT EXISTS messages (id TEXT PRIMARY KEY, ts INTEGER, json TEXT, peer INTEGER, grp INTEGER);
CREATE INDEX IF NOT EXISTS messages_peer ON messages(peer, grp, ts);
CREATE TABLE IF NOT EXISTS emergencies (id TEXT PRIMARY KEY, started INTEGER, state TEXT, json TEXT);
CREATE TABLE IF NOT EXISTS commands (id TEXT PRIMARY KEY, ts INTEGER, json TEXT);
CREATE TABLE IF NOT EXISTS audit (ts INTEGER, actor TEXT, action TEXT, target TEXT, detail TEXT);
`

// Open opens (and migrates) the database in dir.
func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(filepath.Join(dir, "recordings"), 0o750); err != nil {
		return nil, err
	}
	dsn := "file:" + filepath.Join(dir, "dispatch.db") +
		"?_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(schema); err != nil {
		return nil, fmt.Errorf("migrate: %w", err)
	}
	if err := addColumn(db, "subscribers", "inhibited", "INTEGER DEFAULT 0"); err != nil {
		return nil, fmt.Errorf("migrate: %w", err)
	}
	if err := addColumn(db, "calls", "restricted", "INTEGER DEFAULT 0"); err != nil {
		return nil, fmt.Errorf("migrate: %w", err)
	}
	s := &Store{db: db, dir: dir, recDir: filepath.Join(dir, "recordings")}
	var pending bool
	if _, err := s.GetJSON(factoryLoginKey, &pending); err != nil {
		return nil, fmt.Errorf("factory login state: %w", err)
	}
	s.factoryLogin.Store(pending)
	if err := s.dropStaleFactoryLogin(); err != nil {
		return nil, err
	}
	return s, nil
}

// addColumn extends a table created by an earlier version.
func addColumn(db *sql.DB, table, col, def string) error {
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info(?) WHERE name=?`, table, col).Scan(&n); err != nil || n > 0 {
		return err
	}
	_, err := db.Exec(`ALTER TABLE ` + table + ` ADD COLUMN ` + col + ` ` + def)
	return err
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

// Dir is the data directory.
func (s *Store) Dir() string { return s.dir }

// RecordingsDir is where raw AMBE recordings live.
func (s *Store) RecordingsDir() string { return s.recDir }

// NewID returns a random 16-hex-char ID.
func NewID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func ms(t time.Time) int64 { return t.UnixMilli() }
func fromMs(v sql.NullInt64) *time.Time {
	if !v.Valid || v.Int64 == 0 {
		return nil
	}
	t := time.UnixMilli(v.Int64).UTC()
	return &t
}

// ---- key/value (config) ----

// GetJSON loads a JSON value into dst; returns false if absent.
func (s *Store) GetJSON(key string, dst any) (bool, error) {
	var v string
	err := s.db.QueryRow(`SELECT v FROM kv WHERE k=?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, json.Unmarshal([]byte(v), dst)
}

// PutJSON stores a JSON value.
func (s *Store) PutJSON(key string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`INSERT INTO kv(k,v) VALUES(?,?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, key, string(b))
	return err
}

// ---- users & sessions ----

func (s *Store) UserCount() int {
	var n int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&n)
	return n
}

func (s *Store) Users() ([]model.User, error) {
	rows, err := s.db.Query(`SELECT username, role FROM users ORDER BY username`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.User{}
	for rows.Next() {
		var u model.User
		if err := rows.Scan(&u.Username, &u.Role); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// EnsureDefaultLogin creates the factory account when no user exists yet.
// The account can only be used to set a new password.
func (s *Store) EnsureDefaultLogin() error {
	h, err := bcrypt.GenerateFromPassword([]byte(DefaultPassword), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var n int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	if _, err := tx.Exec(`INSERT INTO users(username,hash,role) VALUES(?,?,'admin')`, DefaultUser, string(h)); err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT INTO kv(k,v) VALUES(?,'true') ON CONFLICT(k) DO UPDATE SET v=excluded.v`, factoryLoginKey); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.factoryLogin.Store(true)
	return nil
}

// DefaultLoginActive reports whether the factory password is still in use,
// i.e. the device has not been set up.
func (s *Store) DefaultLoginActive() bool { return s.factoryLogin.Load() }

// dropStaleFactoryLogin removes the factory account when another admin exists.
// Version 0.1.39 left it behind when a device was provisioned after its first
// start.
func (s *Store) dropStaleFactoryLogin() error {
	if !s.factoryLogin.Load() {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var n int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM users WHERE role='admin' AND username<>?`, DefaultUser).Scan(&n); err != nil || n == 0 {
		return err
	}
	if _, err := endFactoryLogin(tx, "", true); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.factoryLogin.Store(false)
	return nil
}

// endFactoryLogin ends the factory state inside tx and signs out everyone who
// used the well-known password, except session keep. With remove the account
// goes as well. It reports whether the state was active; the caller clears
// s.factoryLogin after the commit.
func endFactoryLogin(tx *sql.Tx, keep string, remove bool) (bool, error) {
	res, err := tx.Exec(`DELETE FROM kv WHERE k=?`, factoryLoginKey)
	if err != nil {
		return false, err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return false, err
	}
	if _, err := tx.Exec(`DELETE FROM sessions WHERE username=? AND id<>?`, DefaultUser, keep); err != nil {
		return false, err
	}
	if remove {
		if _, err := tx.Exec(`DELETE FROM users WHERE username=?`, DefaultUser); err != nil {
			return false, err
		}
	}
	return true, nil
}

func validRole(r string) bool { return r == "admin" || r == "dispatcher" || r == "viewer" }

// PutUser creates or updates a user. Empty password keeps the existing hash.
// A new password for the factory account, or another admin account next to it,
// ends the factory login. A new password signs the user out everywhere.
func (s *Store) PutUser(username, password, role string) error {
	return s.putUser(username, password, role, "")
}

// PutUserKeep is PutUser for a user changing their own password: session keep
// stays signed in.
func (s *Store) PutUserKeep(username, password, role, keep string) error {
	return s.putUser(username, password, role, keep)
}

// SetFirstPassword replaces the factory password; only session keep stays
// signed in.
func (s *Store) SetFirstPassword(password, keep string) error {
	return s.putUser(DefaultUser, password, "admin", keep)
}

func (s *Store) putUser(username, password, role, keep string) error {
	username = strings.TrimSpace(username)
	if username == "" || len(username) > 64 {
		return errors.New("invalid username")
	}
	if !validRole(role) {
		return errors.New("invalid role")
	}
	if password == "" {
		res, err := s.db.Exec(`UPDATE users SET role=? WHERE username=?`, role, username)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return errors.New("password required for new user")
		}
		return nil
	}
	if len(password) < 8 {
		return errors.New("password must have at least 8 characters")
	}
	h, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`INSERT INTO users(username,hash,role) VALUES(?,?,?)
		ON CONFLICT(username) DO UPDATE SET hash=excluded.hash, role=excluded.role`, username, string(h), role); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM sessions WHERE username=? AND id<>?`, username, keep); err != nil {
		return err
	}
	ended := false
	if username == DefaultUser || role == "admin" {
		if ended, err = endFactoryLogin(tx, keep, username != DefaultUser); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if ended {
		s.factoryLogin.Store(false)
	}
	return nil
}

func (s *Store) DeleteUser(username string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`DELETE FROM sessions WHERE username=?`, username); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM users WHERE username=?`, username); err != nil {
		return err
	}
	ended := false
	if username == DefaultUser {
		if ended, err = endFactoryLogin(tx, "", true); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if ended {
		s.factoryLogin.Store(false)
	}
	return nil
}

// CheckPassword verifies credentials and returns the role.
func (s *Store) CheckPassword(username, password string) (string, bool) {
	_, role, ok := s.verify(username, password)
	return role, ok
}

// verify checks credentials and returns the hash they matched.
func (s *Store) verify(username, password string) (hash, role string, ok bool) {
	if err := s.db.QueryRow(`SELECT hash, role FROM users WHERE username=?`, username).Scan(&hash, &role); err != nil {
		// spend comparable time to avoid user enumeration by timing
		_ = bcrypt.CompareHashAndPassword([]byte("$2a$10$7EqJtq98hPqEX7fNZaFWoOhi5BWX4Z6gZ5sMPFqz5Q9Y8Qe1yZ1Ia"), []byte(password))
		return "", "", false
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) != nil {
		return "", "", false
	}
	return hash, role, true
}

// Login checks credentials and opens a session. The session is only created
// while the verified password is still the current one, so a password change
// during the (slow) check cannot leave a session of the old password behind.
func (s *Store) Login(username, password string, ttl time.Duration) (sid, role string, ok bool, err error) {
	hash, role, ok := s.verify(username, password)
	if !ok {
		return "", "", false, nil
	}
	sid, ok, err = s.sessionFor(username, hash, ttl)
	return sid, role, ok, err
}

func (s *Store) sessionFor(username, hash string, ttl time.Duration) (string, bool, error) {
	id := newSessionID()
	res, err := s.db.Exec(`INSERT INTO sessions(id,username,expires) SELECT ?,username,? FROM users WHERE username=? AND hash=?`,
		id, ms(time.Now().Add(ttl)), username, hash)
	if err != nil {
		return "", false, err
	}
	n, err := res.RowsAffected()
	if err != nil || n == 0 {
		return "", false, err
	}
	_, _ = s.db.Exec(`DELETE FROM sessions WHERE expires < ?`, ms(time.Now()))
	return id, true, nil
}

func newSessionID() string {
	var b [24]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func (s *Store) NewSession(username string, ttl time.Duration) (string, error) {
	id := newSessionID()
	_, err := s.db.Exec(`INSERT INTO sessions(id,username,expires) VALUES(?,?,?)`, id, username, ms(time.Now().Add(ttl)))
	_, _ = s.db.Exec(`DELETE FROM sessions WHERE expires < ?`, ms(time.Now()))
	return id, err
}

// Session resolves a session ID to a user.
func (s *Store) Session(id string) (model.User, bool) {
	var u model.User
	var exp int64
	// Read before the session: once the flag is seen cleared, sessions of the
	// factory password are gone from the table too.
	factory := s.DefaultLoginActive()
	err := s.db.QueryRow(`SELECT s.username, u.role, s.expires FROM sessions s JOIN users u ON u.username=s.username WHERE s.id=?`, id).
		Scan(&u.Username, &u.Role, &exp)
	if err != nil || exp < ms(time.Now()) {
		return u, false
	}
	u.MustChangePassword = u.Username == DefaultUser && factory
	return u, true
}

func (s *Store) DeleteSession(id string) { _, _ = s.db.Exec(`DELETE FROM sessions WHERE id=?`, id) }

// Audit appends to the audit log.
func (s *Store) Audit(actor, action, target, detail string) {
	_, _ = s.db.Exec(`INSERT INTO audit(ts,actor,action,target,detail) VALUES(?,?,?,?,?)`, ms(time.Now()), actor, action, target, detail)
}

// ---- subscribers ----

func scanSub(sc interface{ Scan(...any) error }) (model.Subscriber, error) {
	var sub model.Subscriber
	var cs, name, unit, notes, vendor, ch, pos, bat sql.NullString
	var online int
	var last sql.NullInt64
	if err := sc.Scan(&sub.ID, &cs, &name, &unit, &notes, &vendor, &online, &last, &ch, &pos, &bat, &sub.Inhibited); err != nil {
		return sub, err
	}
	sub.Callsign, sub.Name, sub.Unit, sub.Notes, sub.Vendor, sub.LastChannel = cs.String, name.String, unit.String, notes.String, vendor.String, ch.String
	sub.Online = online != 0
	sub.LastSeen = fromMs(last)
	if pos.Valid && pos.String != "" {
		var p model.Position
		if json.Unmarshal([]byte(pos.String), &p) == nil {
			sub.Position = &p
		}
	}
	if bat.Valid && bat.String != "" {
		var b model.Battery
		if json.Unmarshal([]byte(bat.String), &b) == nil {
			sub.Battery = &b
		}
	}
	return sub, nil
}

const subCols = `id, callsign, name, unit, notes, vendor, online, last_seen, last_channel, pos_json, battery_json, COALESCE(inhibited,0)`

func (s *Store) Subscribers() ([]model.Subscriber, error) {
	rows, err := s.db.Query(`SELECT ` + subCols + ` FROM subscribers ORDER BY COALESCE(last_seen,0) DESC LIMIT 5000`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.Subscriber{}
	for rows.Next() {
		sub, err := scanSub(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, sub)
	}
	return out, rows.Err()
}

func (s *Store) Subscriber(id uint32) (model.Subscriber, bool) {
	sub, err := scanSub(s.db.QueryRow(`SELECT `+subCols+` FROM subscribers WHERE id=?`, id))
	if err != nil {
		return model.Subscriber{ID: id}, false
	}
	return sub, true
}

// UpdateDirectory edits the human-maintained fields.
func (s *Store) UpdateDirectory(sub model.Subscriber) error {
	_, err := s.db.Exec(`INSERT INTO subscribers(id,callsign,name,unit,notes,vendor) VALUES(?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET callsign=excluded.callsign, name=excluded.name, unit=excluded.unit,
		notes=excluded.notes, vendor=excluded.vendor`, sub.ID, sub.Callsign, sub.Name, sub.Unit, sub.Notes, sub.Vendor)
	return err
}

// Seen records activity of a radio.
func (s *Store) Seen(id uint32, channel string, at time.Time) {
	_, _ = s.db.Exec(`INSERT INTO subscribers(id,last_seen,last_channel) VALUES(?,?,?)
		ON CONFLICT(id) DO UPDATE SET last_seen=excluded.last_seen, last_channel=excluded.last_channel`, id, ms(at), channel)
}

func (s *Store) SetOnline(id uint32, online bool) {
	v := 0
	if online {
		v = 1
	}
	_, _ = s.db.Exec(`INSERT INTO subscribers(id,online) VALUES(?,?) ON CONFLICT(id) DO UPDATE SET online=excluded.online`, id, v)
}

// SetInhibited records whether a radio confirmed being disabled over the air.
func (s *Store) SetInhibited(id uint32, inhibited bool) {
	_, _ = s.db.Exec(`INSERT INTO subscribers(id,inhibited) VALUES(?,?) ON CONFLICT(id) DO UPDATE SET inhibited=excluded.inhibited`, id, inhibited)
}

func (s *Store) SetBattery(id uint32, b model.Battery) {
	j, _ := json.Marshal(b)
	_, _ = s.db.Exec(`INSERT INTO subscribers(id,battery_json) VALUES(?,?) ON CONFLICT(id) DO UPDATE SET battery_json=excluded.battery_json`, id, string(j))
}

// AddPosition stores a fix and updates the subscriber's last position.
func (s *Store) AddPosition(p model.Position) {
	j, err := json.Marshal(p)
	if err != nil {
		return
	}
	_, _ = s.db.Exec(`INSERT INTO positions(id,ts,lat,lon,json) VALUES(?,?,?,?,?)`, p.ID, ms(p.TS), p.Lat, p.Lon, string(j))
	_, _ = s.db.Exec(`INSERT INTO subscribers(id,pos_json) VALUES(?,?) ON CONFLICT(id) DO UPDATE SET pos_json=excluded.pos_json`, p.ID, string(j))
}

func (s *Store) Positions(id uint32, since time.Time, limit int) ([]model.Position, error) {
	q := `SELECT json FROM positions WHERE ts >= ?`
	args := []any{ms(since)}
	if id != 0 {
		q += ` AND id = ?`
		args = append(args, id)
	}
	q += ` ORDER BY ts DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.Position{}
	for rows.Next() {
		var j string
		var p model.Position
		if rows.Scan(&j) == nil && json.Unmarshal([]byte(j), &p) == nil {
			out = append(out, p)
		}
	}
	return out, rows.Err()
}

// ---- calls ----

func (s *Store) SaveCall(c *model.Call) error {
	tags, _ := json.Marshal(c.Tags)
	if c.Tags == nil {
		tags = []byte("[]")
	}
	var pos []byte
	if c.Position != nil {
		pos, _ = json.Marshal(c.Position)
	}
	var end any
	if c.End != nil {
		end = ms(*c.End)
	}
	_, err := s.db.Exec(`INSERT INTO calls(id,channel,slot,src,dst,type,emergency,start,end,duration_ms,ber,rssi,talker_alias,pos_json,origin,dispatcher,tags,notes,frames,audio_path,restricted)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET end=excluded.end, duration_ms=excluded.duration_ms, ber=excluded.ber, rssi=excluded.rssi,
		talker_alias=excluded.talker_alias, pos_json=excluded.pos_json, emergency=excluded.emergency, frames=excluded.frames,
		src=excluded.src, dst=excluded.dst, type=excluded.type, audio_path=excluded.audio_path, restricted=excluded.restricted`,
		c.ID, c.Channel, c.Slot, c.Src, c.Dst, c.Type, c.Emergency, ms(c.Start), end, c.DurationMs, c.BER, c.RSSI,
		c.TalkerAlias, nullStr(pos), c.Origin, c.Dispatcher, string(tags), c.Notes, c.Frames, c.AudioPath, c.Restricted)
	return err
}

func nullStr(b []byte) any {
	if len(b) == 0 {
		return nil
	}
	return string(b)
}

const callCols = `id,channel,slot,src,dst,type,emergency,start,end,duration_ms,ber,rssi,talker_alias,pos_json,origin,dispatcher,tags,notes,frames,audio_path,COALESCE(restricted,0)`

func scanCall(sc interface{ Scan(...any) error }) (model.Call, error) {
	var c model.Call
	var end sql.NullInt64
	var start int64
	var ber, rssi sql.NullFloat64
	var ta, pos, origin, disp, tags, notes, audio sql.NullString
	var emerg int
	if err := sc.Scan(&c.ID, &c.Channel, &c.Slot, &c.Src, &c.Dst, &c.Type, &emerg, &start, &end, &c.DurationMs, &ber, &rssi,
		&ta, &pos, &origin, &disp, &tags, &notes, &c.Frames, &audio, &c.Restricted); err != nil {
		return c, err
	}
	c.Emergency = emerg != 0
	c.Start = time.UnixMilli(start).UTC()
	c.End = fromMs(end)
	if ber.Valid {
		c.BER = &ber.Float64
	}
	if rssi.Valid {
		c.RSSI = &rssi.Float64
	}
	c.TalkerAlias, c.Origin, c.Dispatcher, c.Notes, c.AudioPath = ta.String, origin.String, disp.String, notes.String, audio.String
	if pos.Valid && pos.String != "" {
		var p model.LatLon
		if json.Unmarshal([]byte(pos.String), &p) == nil {
			c.Position = &p
		}
	}
	c.Tags = []string{}
	if tags.Valid {
		_ = json.Unmarshal([]byte(tags.String), &c.Tags)
	}
	c.HasAudio = c.Frames > 0 && c.AudioPath != ""
	return c, nil
}

// CallQuery filters the call list.
type CallQuery struct {
	Limit  int
	Before string
	Src    uint32
	Dst    uint32
	Tag    string
	Text   string
	Since  time.Time
	// HideRestricted leaves out calls only administrators may know of.
	HideRestricted bool
}

func (s *Store) Calls(q CallQuery) ([]model.Call, error) {
	where := []string{"1=1"}
	args := []any{}
	if q.Before != "" {
		where = append(where, "(start, id) < (SELECT start, id FROM calls WHERE id=?)")
		args = append(args, q.Before)
	}
	if q.Src != 0 {
		where = append(where, "src=?")
		args = append(args, q.Src)
	}
	if q.Dst != 0 {
		where = append(where, "dst=?")
		args = append(args, q.Dst)
	}
	if q.Tag != "" {
		where = append(where, "EXISTS (SELECT 1 FROM json_each(calls.tags) WHERE json_each.value = ?)")
		args = append(args, q.Tag)
	}
	if q.Text != "" {
		where = append(where, "(notes LIKE ? OR talker_alias LIKE ? OR tags LIKE ? OR CAST(src AS TEXT) LIKE ? OR CAST(dst AS TEXT) LIKE ?)")
		t := "%" + q.Text + "%"
		args = append(args, t, t, t, t, t)
	}
	if q.HideRestricted {
		where = append(where, "COALESCE(restricted,0)=0")
	}
	if !q.Since.IsZero() {
		where = append(where, "start >= ?")
		args = append(args, ms(q.Since))
	}
	if q.Limit <= 0 || q.Limit > 500 {
		q.Limit = 50
	}
	args = append(args, q.Limit)
	rows, err := s.db.Query(`SELECT `+callCols+` FROM calls WHERE `+strings.Join(where, " AND ")+` ORDER BY start DESC, id DESC LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.Call{}
	for rows.Next() {
		c, err := scanCall(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) Call(id string) (model.Call, bool) {
	c, err := scanCall(s.db.QueryRow(`SELECT `+callCols+` FROM calls WHERE id=?`, id))
	return c, err == nil
}

func (s *Store) UpdateCallMeta(id string, tags []string, notes string) error {
	if tags == nil {
		tags = []string{}
	}
	t, _ := json.Marshal(tags)
	res, err := s.db.Exec(`UPDATE calls SET tags=?, notes=? WHERE id=?`, string(t), notes, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errors.New("not found")
	}
	return nil
}

// CallsSince counts calls since t, without restricted ones.
func (s *Store) CallsSince(t time.Time) int {
	var n int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM calls WHERE start >= ? AND COALESCE(restricted,0)=0`, ms(t)).Scan(&n)
	return n
}

// PruneRecordings deletes recordings older than the retention period.
func (s *Store) PruneRecordings(olderThan time.Time) int {
	rows, err := s.db.Query(`SELECT id, audio_path FROM calls WHERE start < ? AND audio_path IS NOT NULL AND audio_path != ''`, ms(olderThan))
	if err != nil {
		return 0
	}
	type rec struct{ id, path string }
	var list []rec
	for rows.Next() {
		var r rec
		if rows.Scan(&r.id, &r.path) == nil {
			list = append(list, r)
		}
	}
	rows.Close()
	for _, r := range list {
		_ = os.Remove(filepath.Join(s.recDir, r.path))
		_ = os.Remove(filepath.Join(s.recDir, r.path+".wav"))
		_, _ = s.db.Exec(`UPDATE calls SET audio_path='', frames=0 WHERE id=?`, r.id)
	}
	return len(list)
}

// ---- generic JSON rows: messages, emergencies, commands ----

func (s *Store) SaveMessage(m model.Message) {
	j, _ := json.Marshal(m)
	peer := m.Dst
	if m.Direction == "in" && !m.Group {
		peer = m.Src
	}
	g := 0
	if m.Group {
		g = 1
	}
	_, _ = s.db.Exec(`INSERT INTO messages(id,ts,json,peer,grp) VALUES(?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET json=excluded.json`,
		m.ID, ms(m.TS), string(j), peer, g)
}

func (s *Store) Messages(peer uint32, group *bool, limit int) ([]model.Message, error) {
	q := `SELECT json FROM messages WHERE 1=1`
	args := []any{}
	if peer != 0 {
		q += ` AND peer=?`
		args = append(args, peer)
	}
	if group != nil {
		g := 0
		if *group {
			g = 1
		}
		q += ` AND grp=?`
		args = append(args, g)
	}
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	q += ` ORDER BY ts DESC LIMIT ?`
	args = append(args, limit)
	return queryJSON[model.Message](s.db, q, args...)
}

func (s *Store) SaveEmergency(e model.Emergency) {
	j, err := json.Marshal(e)
	if err != nil {
		return // keep the stored record
	}
	_, _ = s.db.Exec(`INSERT INTO emergencies(id,started,state,json) VALUES(?,?,?,?) ON CONFLICT(id) DO UPDATE SET state=excluded.state, json=excluded.json`,
		e.ID, ms(e.Started), e.State, string(j))
}

func (s *Store) Emergencies(activeOnly bool) ([]model.Emergency, error) {
	q := `SELECT json FROM emergencies`
	if activeOnly {
		q += ` WHERE state != 'cleared'`
	}
	q += ` ORDER BY started DESC LIMIT 200`
	return queryJSON[model.Emergency](s.db, q)
}

func (s *Store) SaveCommand(c model.Command) {
	j, _ := json.Marshal(c)
	_, _ = s.db.Exec(`INSERT INTO commands(id,ts,json) VALUES(?,?,?) ON CONFLICT(id) DO UPDATE SET json=excluded.json`, c.ID, ms(c.TS), string(j))
}

func (s *Store) Commands(limit int) ([]model.Command, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	return queryJSON[model.Command](s.db, `SELECT json FROM commands ORDER BY ts DESC LIMIT ?`, limit)
}

func queryJSON[T any](db *sql.DB, q string, args ...any) ([]T, error) {
	rows, err := db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []T{}
	for rows.Next() {
		var j string
		var v T
		if rows.Scan(&j) == nil && json.Unmarshal([]byte(j), &v) == nil {
			out = append(out, v)
		}
	}
	return out, rows.Err()
}

// ---- deletion ----

// DeleteCalls removes calls with their recordings; it returns how many rows
// were deleted.
func (s *Store) DeleteCalls(ids []string) int {
	n := 0
	for _, id := range ids {
		var path sql.NullString
		if err := s.db.QueryRow(`SELECT audio_path FROM calls WHERE id=?`, id).Scan(&path); err != nil {
			continue
		}
		if path.Valid && path.String != "" {
			_ = os.Remove(filepath.Join(s.recDir, path.String))
			_ = os.Remove(filepath.Join(s.recDir, path.String+".wav"))
		}
		if res, err := s.db.Exec(`DELETE FROM calls WHERE id=?`, id); err == nil {
			if k, _ := res.RowsAffected(); k > 0 {
				n++
			}
		}
	}
	return n
}

const withAudio = `audio_path IS NOT NULL AND audio_path != ''`

// CallCounts returns the number of stored calls and of those with a recording.
func (s *Store) CallCounts() (calls, recordings int, err error) {
	err = s.db.QueryRow(`SELECT COUNT(*), COUNT(CASE WHEN `+withAudio+` THEN 1 END) FROM calls`).Scan(&calls, &recordings)
	return
}

// CallIDs returns the IDs of all calls, or only of those with a recording.
func (s *Store) CallIDs(recorded bool) ([]string, error) {
	q := `SELECT id FROM calls`
	if recorded {
		q += ` WHERE ` + withAudio
	}
	rows, err := s.db.Query(q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// ClearCalls deletes the recordings of many calls, and the calls themselves
// unless they are to be kept. It works in small transactions: one per call
// would take minutes on an SD card, a single one would block everything else.
// It returns the IDs done, also when it fails half way.
func (s *Store) ClearCalls(ids []string, keepCalls bool) ([]string, error) {
	var done []string
	for len(ids) > 0 {
		n := min(len(ids), 200)
		if err := s.clearCalls(ids[:n], keepCalls); err != nil {
			return done, err
		}
		done = append(done, ids[:n]...)
		ids = ids[n:]
	}
	return done, nil
}

func (s *Store) clearCalls(ids []string, keepCalls bool) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	change := `DELETE FROM calls WHERE id=?`
	if keepCalls {
		change = `UPDATE calls SET audio_path='', frames=0 WHERE id=?`
	}
	var files []string
	for _, id := range ids {
		var path sql.NullString
		if err := tx.QueryRow(`SELECT audio_path FROM calls WHERE id=?`, id).Scan(&path); errors.Is(err, sql.ErrNoRows) {
			continue // deleted in the meantime
		} else if err != nil {
			return err
		}
		if path.String != "" {
			files = append(files, path.String)
		}
		if _, err := tx.Exec(change, id); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	for _, f := range files {
		_ = os.Remove(filepath.Join(s.recDir, f))
		_ = os.Remove(filepath.Join(s.recDir, f+".wav"))
	}
	return nil
}

// DeleteSubscribers removes radios from the directory together with their
// position history. Calls and messages stay.
func (s *Store) DeleteSubscribers(ids []uint32) int {
	n := 0
	for _, id := range ids {
		if res, err := s.db.Exec(`DELETE FROM subscribers WHERE id=?`, id); err == nil {
			if k, _ := res.RowsAffected(); k > 0 {
				n++
			}
		}
		_, _ = s.db.Exec(`DELETE FROM positions WHERE id=?`, id)
	}
	return n
}

// DeleteMessages removes single messages.
func (s *Store) DeleteMessages(ids []string) int {
	n := 0
	for _, id := range ids {
		if res, err := s.db.Exec(`DELETE FROM messages WHERE id=?`, id); err == nil {
			if k, _ := res.RowsAffected(); k > 0 {
				n++
			}
		}
	}
	return n
}

// DeleteThread removes all messages exchanged with a radio or talkgroup.
func (s *Store) DeleteThread(peer uint32, group bool) int {
	g := 0
	if group {
		g = 1
	}
	res, err := s.db.Exec(`DELETE FROM messages WHERE peer=? AND grp=?`, peer, g)
	if err != nil {
		return 0
	}
	k, _ := res.RowsAffected()
	return int(k)
}
