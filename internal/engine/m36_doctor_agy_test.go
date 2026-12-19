package engine

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func fakeAgyBin(t *testing.T, body string) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "agy")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
	old := AgyBin
	AgyBin = p
	t.Cleanup(func() { AgyBin = old })
}

const goodAgy = `if [ "$1" = --version ]; then echo "agy 1.2.3"; exit 0; fi
read x && exit 9
echo '{"status":"SUCCESS","response":"OK","conversation_id":"c"}'
`

func TestM36DoctorAgyAllPass(t *testing.T) {
	fakeAgyBin(t, goodAgy)
	root := t.TempDir()
	write(t, root, ".agents/agents/ship-builder.md", "name: ship-builder\n")
	write(t, root, ".agents/agents/ship-builder-lite.md", "name: ship-builder-lite\n")
	out := DoctorAgy(context.Background(), root)
	if strings.Contains(out, "FAIL") || !strings.Contains(out, "agy version: agy 1.2.3") || !strings.Contains(out, "SUCCESS, response OK") ||
		!strings.Contains(out, "can't prove that the MCP servers") || !strings.Contains(out, "8.3") {
		t.Fatalf("doctor:\n%s", out)
	}
}

func TestM36DoctorAgyReportsEachFailure(t *testing.T) {
	root := t.TempDir()
	write(t, root, ".agents/agents/ship-builder.md", "name: ship-builder\n")
	fakeAgyBin(t, `[ "$1" = --version ] && echo v1 && exit 0
exit 0
`)
	out := DoctorAgy(context.Background(), root)
	if !strings.Contains(out, "[FAIL] agy -p \"Reply with OK\": printed nothing") || !strings.Contains(out, "[FAIL] role file "+filepath.Join(root, ".agents", "agents", "ship-builder-lite.md")) || !strings.Contains(out, "[ok  ] role file") {
		t.Fatalf("doctor:\n%s", out)
	}
	fakeAgyBin(t, `[ "$1" = --version ] && echo v1 && exit 0
echo '{"status":"ERROR","response":"","error":"no quota"}'
`)
	if out := DoctorAgy(context.Background(), root); !strings.Contains(out, "[FAIL] agy -p") || !strings.Contains(out, "expected status SUCCESS") {
		t.Fatalf("bad status:\n%s", out)
	}
	old := agyProbeTimeout
	agyProbeTimeout = 200 * time.Millisecond
	defer func() { agyProbeTimeout = old }()
	fakeAgyBin(t, `[ "$1" = --version ] && echo v1 && exit 0
sleep 5
`)
	if out := DoctorAgy(context.Background(), root); !strings.Contains(out, "[FAIL] agy -p") {
		t.Fatalf("timeout:\n%s", out)
	}
	AgyBin = filepath.Join(t.TempDir(), "nope")
	if out := DoctorAgy(context.Background(), root); !strings.Contains(out, "[FAIL] agy on PATH") {
		t.Fatalf("missing:\n%s", out)
	}
}
