package engine

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/iD024/ship/internal/record"
)

// The state of an item is only ever computed from its log, so what Project makes of a log
// must not change by accident. testdata/state holds logs recorded from test runs that
// contain every kind of event between them, each with the state it gives and a hash over
// the states after each of its events. After a wanted change, look at the difference and
// run the test once with SHIP_UPDATE_GOLDEN=1.
func TestProjectOfRecordedLogs(t *testing.T) {
	t.Parallel()
	logs, _ := filepath.Glob("testdata/state/*.jsonl")
	if len(logs) == 0 {
		t.Fatal("no recorded logs")
	}
	seen := map[string]bool{}
	for _, f := range logs {
		evs := recordedEvents(t, f)
		for _, e := range evs {
			seen[e.Kind] = true
		}
		got := dumpStates(evs)
		golden := strings.TrimSuffix(f, ".jsonl") + ".state"
		if os.Getenv("SHIP_UPDATE_GOLDEN") != "" {
			if err := os.WriteFile(golden, []byte(got), 0o644); err != nil {
				t.Fatal(err)
			}
			continue
		}
		want, err := os.ReadFile(golden)
		if err != nil {
			t.Fatal(err)
		}
		if got != string(want) {
			t.Errorf("%s: the projected state changed:\n%s", f, firstDifference(string(want), got))
		}
	}
	for k := range folds {
		if !seen[k] {
			t.Errorf("no recorded log has a %s event", k)
		}
	}
}

func recordedEvents(t *testing.T, file string) []record.Event {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var out []record.Event
	for _, l := range bytes.Split(b, []byte("\n")) {
		var e record.Event
		if json.Unmarshal(l, &e) == nil && e.Kind != "" {
			out = append(out, e)
		}
	}
	return out
}

// dumpStates is the state after the last event, one field per line, and a hash over the
// state after each event.
func dumpStates(evs []record.Event) string {
	h := sha256.New()
	last := ""
	for i := range evs {
		var b strings.Builder
		dumpValue(&b, "", reflect.ValueOf(Project(evs[:i+1])))
		last = b.String()
		fmt.Fprintf(h, "%d\n%s", i, last)
	}
	return fmt.Sprintf("%safter each of %d events: %x\n", last, len(evs), h.Sum(nil))
}

// dumpValue writes every field that isn't empty, unexported ones too, as path = value. A
// new field that a log doesn't fill therefore changes nothing.
func dumpValue(b *strings.Builder, path string, v reflect.Value) {
	switch v.Kind() {
	case reflect.Pointer, reflect.Interface:
		if !v.IsNil() {
			dumpValue(b, path, v.Elem())
		}
	case reflect.Struct:
		if v.Type() == reflect.TypeFor[time.Time]() {
			if v.CanInterface() {
				if ts := v.Interface().(time.Time); !ts.IsZero() {
					fmt.Fprintf(b, "%s = %s\n", path, ts.UTC().Format(time.RFC3339Nano))
				}
			}
			return
		}
		for i := range v.NumField() {
			dumpValue(b, path+"."+v.Type().Field(i).Name, v.Field(i))
		}
	case reflect.Map:
		keys := v.MapKeys()
		slices.SortFunc(keys, func(a, b reflect.Value) int { return strings.Compare(fmt.Sprint(a), fmt.Sprint(b)) })
		for _, k := range keys {
			p := fmt.Sprintf("%s[%v]", path, k)
			fmt.Fprintf(b, "%s\n", p)
			dumpValue(b, p, v.MapIndex(k))
		}
	case reflect.Slice, reflect.Array:
		for i := range v.Len() {
			p := fmt.Sprintf("%s[%d]", path, i)
			fmt.Fprintf(b, "%s\n", p)
			dumpValue(b, p, v.Index(i))
		}
	default:
		if !v.IsZero() {
			fmt.Fprintf(b, "%s = %q\n", path, fmt.Sprint(v))
		}
	}
}

func firstDifference(want, got string) string {
	w, g := strings.Split(want, "\n"), strings.Split(got, "\n")
	for i := range max(len(w), len(g)) {
		a, b := "(end)", "(end)"
		if i < len(w) {
			a = w[i]
		}
		if i < len(g) {
			b = g[i]
		}
		if a != b {
			return fmt.Sprintf("line %d\n was %s\n now %s", i+1, a, b)
		}
	}
	return "nothing"
}
