package record

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A crash can leave NUL bytes after the last line, or a last line whose tail is NULs. The
// log opens at its last whole event and takes new ones.
func TestM310LogSurvivesNulTail(t *testing.T) {
	for name, tail := range map[string]string{
		"NULs":              string(make([]byte, 1587)),
		"cut line and NULs": `{"schema":"ship.event/1","seq":3,"ki` + string(make([]byte, 64)) + "\n" + string(make([]byte, 64)),
		"cut line":          `{"schema":"ship.event/1","seq":3`,
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			l, err := Open(dir, "it_X")
			if err != nil {
				t.Fatal(err)
			}
			w, _, err := l.Acquire("s1", "lead", os.Getpid(), time.Hour, false)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := l.Append(w, "note", "", map[string]string{"text": "a"}); err != nil {
				t.Fatal(err)
			}
			f, err := os.OpenFile(filepath.Join(dir, "events.jsonl"), os.O_APPEND|os.O_WRONLY, 0)
			if err != nil {
				t.Fatal(err)
			}
			f.WriteString(tail)
			f.Close()
			evs, rec, err := l.Events()
			if err != nil || len(evs) != 2 || rec == nil {
				t.Fatalf("events: %v %d %+v", err, len(evs), rec)
			}
			if _, err := l.Append(w, "note", "", map[string]string{"text": "b"}); err != nil {
				t.Fatal(err)
			}
			if evs, _, err := l.Events(); err != nil || len(evs) != 3 {
				t.Fatalf("after: %v %d", err, len(evs))
			}
		})
	}
}
