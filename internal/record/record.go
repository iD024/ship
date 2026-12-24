// Package record is the append-only, hash-chained event log of one work item, plus its lease.
//
// Files in an item directory:
//
//	events.jsonl  one ship.event/1 JSON object per line
//	lease.json    current writer: session, pid, epoch, expiry
//	.lock         flock taken around every read-modify-write
//
// Stale-writer protection: every lease acquisition bumps the epoch, and Append refuses a
// writer whose (session, epoch) is not the current lease. A writer that lost its lease
// (expired and taken over) can never append again with its old epoch.
package record

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/iD024/ship/internal/fsx"
	"github.com/iD024/ship/internal/ids"
)

const Schema = "ship.event/1"

// Event is one line of events.jsonl.
type Event struct {
	Schema   string          `json:"schema"`
	ID       string          `json:"id"`
	Seq      int             `json:"seq"`
	TS       time.Time       `json:"ts"`
	Item     string          `json:"item"`
	Actor    string          `json:"actor"` // lead | user | engine
	Session  string          `json:"session"`
	Epoch    int             `json:"epoch"`
	Kind     string          `json:"kind"`
	Snapshot string          `json:"snapshot,omitempty"`
	Payload  json.RawMessage `json:"payload,omitempty"`
	Prev     string          `json:"prev"`
	Hash     string          `json:"hash"`
}

func (e *Event) computeHash() (string, error) {
	c := *e
	c.Hash = ""
	b, err := json.Marshal(&c)
	if err != nil {
		return "", err
	}
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:]), nil
}

// Decode unmarshals the payload into v.
func (e *Event) Decode(v any) error {
	if len(e.Payload) == 0 {
		return nil
	}
	return json.Unmarshal(e.Payload, v)
}

// Writer identifies who appends. Epoch must match the current lease.
type Writer struct {
	Session string
	Actor   string
	Epoch   int
}

// Lease is the single-writer claim on an item.
type Lease struct {
	Session  string    `json:"session"`
	Actor    string    `json:"actor"`
	PID      int       `json:"pid"`
	PIDStart string    `json:"pid_start"`
	Epoch    int       `json:"epoch"`
	Acquired time.Time `json:"acquired"`
	Expires  time.Time `json:"expires"`
}

// Live reports whether the lease still binds other sessions at time now.
func (l *Lease) Live(now time.Time) bool {
	if l == nil || l.Session == "" {
		return false
	}
	if now.After(l.Expires) {
		return false
	}
	if l.PID > 0 && !fsx.Alive(l.PID, l.PIDStart) {
		return false // owner process is gone (same machine)
	}
	return true
}

var (
	ErrStaleWriter = errors.New("stale writer: this session no longer holds the item's lease (another session took over); re-run ship_start to see the current state")
	ErrCorrupt     = errors.New("event log corrupt")
)

// LeaseHeldError is returned when another live session holds the lease.
type LeaseHeldError struct{ Holder Lease }

func (e *LeaseHeldError) Error() string {
	return fmt.Sprintf("item is held by session %s (%s, pid %d) until %s; ask the user before taking over",
		e.Holder.Session, e.Holder.Actor, e.Holder.PID, e.Holder.Expires.Format(time.RFC3339))
}

// Log is one item's event log.
type Log struct {
	Dir  string
	Item string
	Now  func() time.Time
}

// Open returns the log for an item directory (created if missing).
func Open(dir, item string) (*Log, error) {
	if err := fsx.MkdirPrivate(dir); err != nil {
		return nil, err
	}
	return &Log{Dir: dir, Item: item, Now: time.Now}, nil
}

func (l *Log) path() string      { return filepath.Join(l.Dir, "events.jsonl") }
func (l *Log) leasePath() string { return filepath.Join(l.Dir, "lease.json") }
func (l *Log) lock() (*fsx.Lock, error) {
	return fsx.LockFile(filepath.Join(l.Dir, ".lock"))
}

// Recovery describes a torn tail that was cut off on read.
type Recovery struct {
	TruncatedBytes int
}

// readAll parses the file; a torn or invalid *last* line is cut off (returned as recovery).
// Any invalid line before the last is corruption. Caller holds the lock.
func (l *Log) readAll(repair bool) ([]Event, *Recovery, error) {
	b, err := os.ReadFile(l.path())
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	var evs []Event
	off := 0
	prev := ""
	for off < len(b) {
		nl := bytes.IndexByte(b[off:], '\n')
		var line []byte
		complete := nl >= 0
		if complete {
			line = b[off : off+nl]
		} else {
			line = b[off:]
		}
		line = bytes.TrimLeft(line, "\x00")
		var e Event
		ok := complete && json.Unmarshal(line, &e) == nil
		if ok {
			h, herr := e.computeHash()
			ok = herr == nil && h == e.Hash && e.Prev == prev && e.Seq == len(evs)+1
		}
		if !ok {
			isLast := !complete || len(bytes.Trim(b[off+nl+1:], "\x00 \t\r\n")) == 0 // a crash can leave NULs behind it
			if !isLast {
				return evs, nil, fmt.Errorf("%w: %s line %d", ErrCorrupt, l.path(), len(evs)+1)
			}
			rec := &Recovery{TruncatedBytes: len(b) - off}
			if repair {
				if err := os.Truncate(l.path(), int64(off)); err != nil {
					return evs, rec, err
				}
			}
			return evs, rec, nil
		}
		evs = append(evs, e)
		prev = e.Hash
		off += nl + 1
	}
	return evs, nil, nil
}

// Events reads and verifies the whole log, repairing a torn last line.
func (l *Log) Events() ([]Event, *Recovery, error) {
	lk, err := l.lock()
	if err != nil {
		return nil, nil, err
	}
	defer lk.Unlock()
	return l.readAll(true)
}

// Peek reads an item directory's events and lease without changing anything in it: no
// lock file, and a torn last line is left as it is.
func Peek(dir string) ([]Event, *Lease, error) {
	l := &Log{Dir: dir, Item: filepath.Base(dir), Now: time.Now}
	evs, _, err := l.readAll(false)
	if err != nil {
		return nil, nil, err
	}
	le, err := l.readLease()
	return evs, le, err
}

func (l *Log) readLease() (*Lease, error) {
	b, err := os.ReadFile(l.leasePath())
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var le Lease
	if err := json.Unmarshal(b, &le); err != nil {
		return nil, nil // unreadable lease = no lease; epoch recovered from events
	}
	return &le, nil
}

// CurrentLease returns the lease on file (may be expired).
func (l *Log) CurrentLease() (*Lease, error) {
	lk, err := l.lock()
	if err != nil {
		return nil, err
	}
	defer lk.Unlock()
	return l.readLease()
}

// Acquire takes (or renews) the lease for session. If another live session holds it and
// takeover is false, it returns *LeaseHeldError. A new holder always gets a higher epoch.
// It appends a lease_acquired event when the holder changes. Returns the writer to use.
func (l *Log) Acquire(session, actor string, pid int, ttl time.Duration, takeover bool) (Writer, bool, error) {
	lk, err := l.lock()
	if err != nil {
		return Writer{}, false, err
	}
	defer lk.Unlock()
	now := l.Now()
	evs, _, err := l.readAll(true)
	if err != nil {
		return Writer{}, false, err
	}
	cur, err := l.readLease()
	if err != nil {
		return Writer{}, false, err
	}
	maxEpoch := 0
	for _, e := range evs {
		if e.Epoch > maxEpoch {
			maxEpoch = e.Epoch
		}
	}
	if cur != nil && cur.Epoch > maxEpoch {
		maxEpoch = cur.Epoch
	}
	if cur != nil && cur.Session == session && cur.Epoch == maxEpoch && !now.After(cur.Expires) {
		cur.Expires = now.Add(ttl)
		if err := l.writeLease(cur); err != nil {
			return Writer{}, false, err
		}
		return Writer{Session: session, Actor: actor, Epoch: cur.Epoch}, false, nil
	}
	tookOver := false
	if cur != nil && cur.Session != session && cur.Live(now) {
		if !takeover {
			return Writer{}, false, &LeaseHeldError{Holder: *cur}
		}
		tookOver = true
	}
	nl := &Lease{Session: session, Actor: actor, PID: pid, PIDStart: fsx.ProcStart(pid), Epoch: maxEpoch + 1, Acquired: now, Expires: now.Add(ttl)}
	if err := l.writeLease(nl); err != nil {
		return Writer{}, false, err
	}
	w := Writer{Session: session, Actor: actor, Epoch: nl.Epoch}
	payload := map[string]any{"epoch": nl.Epoch, "takeover": tookOver}
	if cur != nil {
		payload["previous_session"] = cur.Session
		payload["previous_expired"] = !cur.Live(now)
	}
	if _, err := l.appendLocked(evs, w, "lease_acquired", "", payload); err != nil {
		return Writer{}, false, err
	}
	return w, tookOver, nil
}

func (l *Log) writeLease(le *Lease) error {
	b, _ := json.MarshalIndent(le, "", "  ")
	return fsx.WriteFileAtomic(l.leasePath(), b, 0o600)
}

// Release gives up the lease if w still holds it.
func (l *Log) Release(w Writer) error {
	lk, err := l.lock()
	if err != nil {
		return err
	}
	defer lk.Unlock()
	cur, err := l.readLease()
	if err != nil || cur == nil || cur.Session != w.Session || cur.Epoch != w.Epoch {
		return err
	}
	cur.Expires = l.Now().Add(-time.Second)
	return l.writeLease(cur)
}

// Append adds one event as writer w. It fails with ErrStaleWriter unless w holds the current lease.
func (l *Log) Append(w Writer, kind, snapshot string, payload any) (Event, error) {
	return l.AppendAt(-1, w, kind, snapshot, payload)
}

// AppendAt rejects a stale decision under the log lock. Packet reads and
// rejected reports are observations and cannot change a gate.
func (l *Log) AppendAt(after int, w Writer, kind, snapshot string, payload any) (Event, error) {
	lk, err := l.lock()
	if err != nil {
		return Event{}, err
	}
	defer lk.Unlock()
	cur, err := l.readLease()
	if err != nil {
		return Event{}, err
	}
	if cur == nil || cur.Session != w.Session || cur.Epoch != w.Epoch {
		return Event{}, ErrStaleWriter
	}
	evs, _, err := l.readAll(true)
	if err != nil {
		return Event{}, err
	}
	if err := checkDecision(evs, after); err != nil {
		return Event{}, err
	}
	for _, e := range evs {
		if e.Epoch > w.Epoch {
			return Event{}, ErrStaleWriter
		}
	}
	return l.appendLocked(evs, w, kind, snapshot, payload)
}

func checkDecision(evs []Event, after int) error {
	if after < 0 {
		return nil
	}
	if after > len(evs) {
		return ErrDecisionChanged
	}
	for _, ev := range evs[after:] {
		if ev.Kind != "review_packet_fetched" && ev.Kind != "review_rejected" && ev.Kind != "review_search" {
			return ErrDecisionChanged
		}
	}
	return nil
}

var ErrDecisionChanged = errors.New("item changed during evaluation; check ship_status and retry")

// SideKinds are the only events a non-holder may append (see AppendSide).
var SideKinds = map[string]bool{"review_packet_fetched": true, "review_search": true, "review_submitted": true, "review_rejected": true,
	// A Builder's claim, writes, runs and report.
	"task_claimed": true, "task_write": true, "task_run": true, "task_reported": true, "task_rejected": true,
	"task_report_failed": true}

// AppendSide appends a reviewer's event without holding the lease. A Reviewer runs in
// a subagent that may use its own SHIP session; it must be able to report while the
// Lead holds the item. The event takes the current epoch, so it never fences the
// holder, and it is serialized with every other append by the log's file lock. Only
// SideKinds are accepted.
func (l *Log) AppendSide(session, actor, kind, snapshot string, payload any) (Event, error) {
	return l.AppendSideAt(-1, session, actor, kind, snapshot, payload)
}

// AppendSideAt rejects a stale decision under the log lock. Packet reads and
// rejected reports are observations and cannot change a gate.
func (l *Log) AppendSideAt(after int, session, actor, kind, snapshot string, payload any) (Event, error) {
	return l.appendSide(after, session, actor, kind, snapshot, payload, nil)
}

// AppendSideIf appends a side event only when allow accepts the events already in the
// log. Both run under the log's file lock, so a budget shared by several processes (two
// Reviewer servers on one packet) can't be overrun: of two calls racing for the last
// slot, exactly one is appended.
func (l *Log) AppendSideIf(session, actor, kind, snapshot string, payload any, allow func([]Event) error) (Event, error) {
	return l.appendSide(-1, session, actor, kind, snapshot, payload, allow)
}

func (l *Log) appendSide(after int, session, actor, kind, snapshot string, payload any, allow func([]Event) error) (Event, error) {
	if !SideKinds[kind] {
		return Event{}, fmt.Errorf("event kind %q needs the item's lease", kind)
	}
	lk, err := l.lock()
	if err != nil {
		return Event{}, err
	}
	defer lk.Unlock()
	evs, _, err := l.readAll(true)
	if err != nil {
		return Event{}, err
	}
	if err := checkDecision(evs, after); err != nil {
		return Event{}, err
	}
	if allow != nil {
		if err := allow(evs); err != nil {
			return Event{}, err
		}
	}
	epoch := 0
	for _, e := range evs {
		epoch = max(epoch, e.Epoch)
	}
	if cur, err := l.readLease(); err == nil && cur != nil {
		epoch = max(epoch, cur.Epoch)
	}
	return l.appendLocked(evs, Writer{Session: session, Actor: actor, Epoch: epoch}, kind, snapshot, payload)
}

func (l *Log) appendLocked(evs []Event, w Writer, kind, snapshot string, payload any) (Event, error) {
	var raw json.RawMessage
	if payload != nil {
		b, err := json.Marshal(payload)
		if err != nil {
			return Event{}, err
		}
		var buf bytes.Buffer
		if err := json.Compact(&buf, b); err != nil {
			return Event{}, err
		}
		raw = buf.Bytes()
	}
	prev := ""
	if n := len(evs); n > 0 {
		prev = evs[n-1].Hash
	}
	e := Event{Schema: Schema, ID: ids.New("ev"), Seq: len(evs) + 1, TS: l.Now().UTC(), Item: l.Item,
		Actor: w.Actor, Session: w.Session, Epoch: w.Epoch, Kind: kind, Snapshot: snapshot, Payload: raw, Prev: prev}
	h, err := e.computeHash()
	if err != nil {
		return Event{}, err
	}
	e.Hash = h
	line, err := json.Marshal(&e)
	if err != nil {
		return Event{}, err
	}
	f, err := os.OpenFile(l.path(), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return Event{}, err
	}
	defer f.Close()
	w2 := bufio.NewWriter(f)
	w2.Write(line)
	w2.WriteByte('\n')
	if err := w2.Flush(); err != nil {
		return Event{}, err
	}
	if err := f.Sync(); err != nil {
		return Event{}, err
	}
	return e, nil
}
