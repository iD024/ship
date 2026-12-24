package trace

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestAppendReadRotate(t *testing.T) {
	dir := t.TempDir()
	old := MaxBytes
	MaxBytes = 2000
	defer func() { MaxBytes = old }()
	for i := range 100 {
		Append(dir, Line{Kind: KindCall, Tool: "ship_status", MS: int64(i)})
	}
	files := Files(dir)
	if len(files) != Keep+1 {
		t.Fatalf("want %d files after rotation, got %v", Keep+1, files)
	}
	for _, f := range files {
		if fi, _ := os.Stat(f); fi.Size() > MaxBytes {
			t.Fatalf("%s is %d bytes, over %d", f, fi.Size(), MaxBytes)
		}
	}
	lines := Read(dir)
	if len(lines) == 0 || lines[len(lines)-1].MS != 99 {
		t.Fatalf("last line should be the newest, got %+v", lines[len(lines)-1])
	}
	for i := 1; i < len(lines); i++ {
		if lines[i].MS < lines[i-1].MS {
			t.Fatalf("lines out of order at %d", i)
		}
	}
}

func TestAppendConcurrentWholeLines(t *testing.T) {
	dir := t.TempDir()
	var wg sync.WaitGroup
	for g := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range 50 {
				Append(dir, Line{Kind: KindCall, Tool: "ship_run", Args: strings.Repeat("x", 200), MS: int64(g*1000 + i)})
			}
		}()
	}
	wg.Wait()
	if n := len(Read(dir)); n != 400 {
		t.Fatalf("want 400 whole lines, got %d", n)
	}
}

func TestOffWritesNothing(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("SHIP_TRACE", "off")
	Append(dir, Line{Kind: KindCall})
	if _, err := os.Stat(filepath.Join(dir, File)); err == nil {
		t.Fatal("SHIP_TRACE=off still wrote a trace file")
	}
}

func TestAppendNeverFailsOnBadDir(t *testing.T) {
	f := filepath.Join(t.TempDir(), "file")
	os.WriteFile(f, []byte("x"), 0o600)
	Append(filepath.Join(f, "sub"), Line{Kind: KindCall}) // must not panic
}

func TestSummarizeArgs(t *testing.T) {
	raw := json.RawMessage(`{"path":"lib/main.dart","content":"` + strings.Repeat("a", 5000) + `","files":["a","b","c"],"opts":{"x":1},"wait_s":30,"token":"ghp_abcdefghijklmnopqrstuvwxyz0123456789AB"}`)
	s := SummarizeArgs(raw)
	if len(s) > maxArgs+4 {
		t.Fatalf("summary too long: %d", len(s))
	}
	for _, want := range []string{"files=[3 items]", "opts={1 keys}", "path=lib/main.dart", "wait_s=30"} {
		if !strings.Contains(s, want) {
			t.Errorf("summary %q lacks %q", s, want)
		}
	}
	if strings.Contains(s, strings.Repeat("a", 61)) {
		t.Errorf("a string was not clipped at 60: %q", s)
	}
	if strings.Contains(s, "ghp_abcdefghijklmnop") {
		t.Errorf("a secret was not redacted: %q", s)
	}
	if !strings.HasPrefix(s, "content=") {
		t.Errorf("keys not sorted: %q", s)
	}
}

func TestAnswer(t *testing.T) {
	var l Line
	Answer(&l, "VERIFIED it_X\nmore\nlines")
	if l.AnswerBytes != 24 || l.AnswerFirst != "VERIFIED it_X" || len(l.AnswerHash) != 12 {
		t.Fatalf("got %+v", l)
	}
}

func TestSettingsAutoOff(t *testing.T) {
	home := t.TempDir()
	now := time.Now()
	if LoadSettings(home).Full(now) {
		t.Fatal("full on by default")
	}
	SaveSettings(home, Settings{FullUntil: now.Add(AutoOff)})
	s := LoadSettings(home)
	if !s.Full(now) || s.Full(now.Add(25*time.Hour)) {
		t.Fatalf("full should be on now and off after 24 h: %+v", s)
	}
}

func TestProjectOff(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, ".ship"), 0o755)
	os.WriteFile(filepath.Join(root, ".ship", "project.json"), []byte(`{"id":"pr_X","trace":false}`), 0o644)
	if !ProjectOff(root) {
		t.Fatal(`"trace": false not honoured`)
	}
	if ProjectOff(t.TempDir()) {
		t.Fatal("a project with no file should trace")
	}
}

func BenchmarkAppend(b *testing.B) {
	dir := b.TempDir()
	l := Line{Kind: KindCall, Tool: "ship_status", Item: "it_01MA4YAG79T24R2C1GDZ", Args: "item=it_01MA4YAG79T24R2C1GDZ"}
	for b.Loop() {
		Append(dir, l)
	}
}
