package engine

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeJSON(t *testing.T, repo, rel string, v any) {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	write(t, repo, rel, string(b))
}

func TestM36SpecFromFileMatchesInline(t *testing.T) {
	t.Parallel()
	repo := specRepo(t)
	e := newEngine(t, t.TempDir())
	inline, _ := specIntake(t, e, repo)
	want := recordSpec(t, e, inline, shopParts, []string{"S2"}, shopQuestion)

	fromFile, _ := specIntake(t, e, repo)
	writeJSON(t, repo, ".ship/intake/spec.json", obj{"parts": withTasks(shopParts), "context": []string{"S2"}, "questions": shopQuestion})
	got, err := e.Record(ctx, RecordInput{Item: fromFile, Kind: "spec", File: ".ship/intake/spec.json"})
	if err != nil {
		t.Fatalf("record from file: %v", err)
	}
	if strings.ReplaceAll(got, fromFile, "X") != strings.ReplaceAll(want, inline, "X") {
		t.Fatalf("file result differs from inline:\n--- file\n%s\n--- inline\n%s", got, want)
	}
}

func TestM36DesignFromFile(t *testing.T) {
	t.Parallel()
	repo := specRepo(t)
	e := newEngine(t, t.TempDir())
	item, _ := specIntake(t, e, repo)
	writeJSON(t, repo, ".ship/intake/design.json", obj{"text": testDesign})
	if _, err := e.Record(ctx, RecordInput{Item: item, Kind: "design", File: ".ship/intake/design.json"}); err != nil {
		t.Fatalf("design from file: %v", err)
	}
}

func TestM36RecordFileMalformedJSON(t *testing.T) {
	t.Parallel()
	repo := specRepo(t)
	e := newEngine(t, t.TempDir())
	item, _ := specIntake(t, e, repo)
	write(t, repo, "bad.json", "{\"parts\": [\n  {\"id\": \"P1\",,}\n]}")
	_, err := e.Record(ctx, RecordInput{Item: item, Kind: "spec", File: "bad.json"})
	if err == nil {
		t.Fatal("malformed JSON accepted")
	}
	for _, want := range []string{"line 2", "column ", "Example:", `"parts"`} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("refusal missing %q: %v", want, err)
		}
	}
	write(t, repo, "badtype.json", `{"text": 5}`)
	_, err = e.Record(ctx, RecordInput{Item: item, Kind: "design", File: "badtype.json"})
	if err == nil || !strings.Contains(err.Error(), "line 1") || !strings.Contains(err.Error(), `"text"`) {
		t.Fatalf("type error refusal: %v", err)
	}
}

func TestM36RecordFileRefusals(t *testing.T) {
	t.Parallel()
	repo := specRepo(t)
	e := newEngine(t, t.TempDir())
	item, _ := specIntake(t, e, repo)
	outside := t.TempDir()
	os.WriteFile(filepath.Join(outside, "x.json"), []byte(`{"text":"hi"}`), 0o644)
	if err := os.Symlink(filepath.Join(outside, "x.json"), filepath.Join(repo, "link.json")); err != nil {
		t.Skip("no symlinks")
	}
	write(t, repo, "big.json", `{"text":"`+strings.Repeat("a", 256*1024)+`"}`)
	for name, file := range map[string]string{
		"dotdot":   "../x.json",
		"absolute": filepath.Join(outside, "x.json"),
		"symlink":  "link.json",
		"big":      "big.json",
		"missing":  "nope.json",
	} {
		_, err := e.Record(ctx, RecordInput{Item: item, Kind: "design", File: file})
		if err == nil {
			t.Errorf("%s: accepted", name)
			continue
		}
		if strings.Contains(err.Error(), "\n") {
			t.Errorf("%s: refusal is more than one line: %v", name, err)
		}
	}
	if _, err := e.Record(ctx, RecordInput{Item: item, Kind: "note", File: "x.json", Text: "n"}); err == nil || !strings.Contains(err.Error(), "file=") {
		t.Errorf("kind note with file: %v", err)
	}
}
