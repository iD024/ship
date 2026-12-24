package trace

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime/pprof"
	rtrace "runtime/trace"
	"strings"
	"sync"
	"time"

	"github.com/iD024/ship/internal/fsx"
)

// CrashDir holds crash reports, goroutine dumps and flight-recorder snapshots beside a
// trace file.
const CrashDir = "crash"

// SlowAfter is when a call still running gets a slow line and a goroutine dump.
var SlowAfter = 15 * time.Second

func stamp(t time.Time) string { return t.Local().Format("20060102-150405.000") }

// crashPath returns dir/crash/<time>-<label>.<ext>, creating the directory.
func crashPath(dir, label, ext string) (string, error) {
	cd := filepath.Join(dir, CrashDir)
	if err := fsx.MkdirPrivate(cd); err != nil {
		return "", err
	}
	label = strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' {
			return r
		}
		return '_'
	}, label)
	return filepath.Join(cd, stamp(time.Now())+"-"+label+"."+ext), nil
}

// WriteCrash writes a panic report: what panicked, the stack, SHIP's version and role,
// the call that was running (already summarised) and the last 50 trace lines of dir.
// It returns the file's path, or "" when it could not be written.
func WriteCrash(dir, role, version, call string, panicked any, stack []byte) string {
	if dir == "" || Off() {
		return ""
	}
	defer func() { _ = recover() }()
	p, err := crashPath(dir, role, "txt")
	if err != nil {
		return ""
	}
	var b bytes.Buffer
	fmt.Fprintf(&b, "SHIP %s panic (%s, pid %d) at %s\n\n", version, role, os.Getpid(), time.Now().Local().Format(time.RFC3339))
	fmt.Fprintf(&b, "panic: %s\n", Clip(fmt.Sprint(panicked), 2000))
	if call != "" {
		fmt.Fprintf(&b, "call: %s\n", call)
	}
	fmt.Fprintf(&b, "\n--- stack ---\n%s\n", stack)
	fmt.Fprintf(&b, "\n--- last 50 trace lines ---\n")
	for _, l := range Tail(dir, 50) {
		j, _ := json.Marshal(l)
		b.Write(j)
		b.WriteByte('\n')
	}
	if err := os.WriteFile(p, b.Bytes(), 0o600); err != nil {
		return ""
	}
	return p
}

// WriteGoroutines writes every goroutine's stack (pprof goroutine, debug=2) to
// dir/crash/<time>-<label>.txt and returns the path ("" on failure).
func WriteGoroutines(dir, label string) string {
	if dir == "" || Off() {
		return ""
	}
	defer func() { _ = recover() }()
	p, err := crashPath(dir, label, "txt")
	if err != nil {
		return ""
	}
	f, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return ""
	}
	defer f.Close()
	fmt.Fprintf(f, "SHIP goroutine dump (pid %d, %s) at %s\n\n", os.Getpid(), label, time.Now().Local().Format(time.RFC3339))
	if pprof.Lookup("goroutine").WriteTo(f, 2) != nil {
		return ""
	}
	return p
}

// Flight is the runtime flight recorder of `ship debug on --deep`: the last seconds of
// the Go execution trace, kept in memory and written out on a slow call, a panic or a
// stop signal.
type Flight struct {
	mu sync.Mutex
	fr *rtrace.FlightRecorder
}

// StartFlight starts the flight recorder, or returns nil when it can't.
func StartFlight() *Flight {
	fr := rtrace.NewFlightRecorder(rtrace.FlightRecorderConfig{MinAge: 10 * time.Second, MaxBytes: 16 << 20})
	if fr.Start() != nil {
		return nil
	}
	return &Flight{fr: fr}
}

// Snapshot writes the recorder's window to dir/crash/<time>-flight-<label>.trace
// (`go tool trace` reads it) and returns the path ("" on failure or when f is nil).
func (f *Flight) Snapshot(dir, label string) string {
	if f == nil || dir == "" {
		return ""
	}
	defer func() { _ = recover() }()
	f.mu.Lock()
	defer f.mu.Unlock()
	p, err := crashPath(dir, "flight-"+label, "trace")
	if err != nil {
		return ""
	}
	out, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return ""
	}
	defer out.Close()
	if _, err := f.fr.WriteTo(out); err != nil {
		return ""
	}
	return p
}

// Stop stops the recorder.
func (f *Flight) Stop() {
	if f != nil {
		f.fr.Stop()
	}
}
