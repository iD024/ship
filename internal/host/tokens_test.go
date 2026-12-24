package host

import (
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// pb helpers build protobuf bytes by hand.
func pbVarint(num int, v uint64) []byte {
	b := []byte{byte(num<<3 | wireVarint)}
	for v >= 0x80 {
		b = append(b, byte(v)|0x80)
		v >>= 7
	}
	return append(b, byte(v))
}

func pbBytes(num int, p []byte) []byte {
	b := pbVarint(num, uint64(len(p)))
	b[0] = byte(num<<3 | wireBytes)
	return append(b, p...)
}

func cat(parts ...[]byte) []byte {
	var out []byte
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

func usageRow(in, out, cw, cr, think, resp uint64) []byte {
	u := cat(pbVarint(1, 1556), pbVarint(2, in), pbVarint(3, out), pbVarint(4, cw), pbVarint(5, cr), pbVarint(9, think), pbVarint(10, resp), pbBytes(11, []byte("rid")))
	return pbBytes(1, pbBytes(4, u))
}

func trajRow(ws string, created time.Time, parent string) []byte {
	b := cat(
		pbBytes(1, cat(pbBytes(1, []byte(ws)), pbBytes(2, []byte(ws)))),
		pbBytes(2, cat(pbVarint(1, uint64(created.Unix())), pbVarint(2, 5))),
		pbBytes(3, []byte("traj")),
	)
	if parent != "" {
		b = append(b, pbBytes(5, []byte(parent))...)
	}
	return cat(b, pbBytes(6, []byte("root")), pbBytes(7, []byte(ws)))
}

func TestDecodeUsage(t *testing.T) {
	u, ok := decodeUsage(usageRow(100, 30, 4, 50, 20, 10))
	if !ok || u != (Usage{Input: 100, Output: 30, CacheWrite: 4, CacheRead: 50, Thinking: 20, Response: 10, Rows: 1}) {
		t.Fatalf("%+v %v", u, ok)
	}
	if _, ok := decodeUsage(usageRow(100, 31, 0, 0, 20, 10)); ok {
		t.Fatal("row with #3 != #9+#10 must be skipped")
	}
	if _, ok := decodeUsage([]byte{0x08, 0x01}); ok {
		t.Fatal("row without a usage message must be skipped")
	}
}

func TestNormWorkspace(t *testing.T) {
	same := [][2]string{
		{"file:///home/u/Projects/App", "/home/u/Projects/App/"},
		{"file:///C:/Users/x/Repo", `C:\Users\x\Repo`},
		{"file:///c%3A/Users/x/Repo", "/mnt/c/Users/x/repo"},
	}
	for _, p := range same[:2] {
		if normWorkspace(p[0]) != normWorkspace(p[1]) {
			t.Errorf("%q != %q (%q vs %q)", p[0], p[1], normWorkspace(p[0]), normWorkspace(p[1]))
		}
	}
	if normWorkspace("file:///home/u/Projects/Other") == normWorkspace("/home/u/Projects/App") {
		t.Error("different workspaces compare equal")
	}
}

func sqlite(t *testing.T, db string, stmts ...string) {
	t.Helper()
	args := append([]string{db}, stmts...)
	if out, err := exec.Command("sqlite3", args...).CombinedOutput(); err != nil {
		t.Fatalf("sqlite3: %v: %s", err, out)
	}
}

func makeDB(t *testing.T, dir, name, ws string, created time.Time, parent string, rows ...[]byte) {
	t.Helper()
	db := filepath.Join(dir, name+".db")
	st := []string{
		"create table gen_metadata(idx integer primary key, data blob, size integer)",
		"create table trajectory_metadata_blob(id integer primary key, data blob)",
		fmt.Sprintf("insert into trajectory_metadata_blob(data) values (X'%s')", hex.EncodeToString(trajRow(ws, created, parent))),
	}
	for i, r := range rows {
		st = append(st, fmt.Sprintf("insert into gen_metadata(idx, data, size) values (%d, X'%s', %d)", i, hex.EncodeToString(r), len(r)))
	}
	for _, s := range st {
		sqlite(t, db, s)
	}
}

func TestTokensConversations(t *testing.T) {
	if _, err := exec.LookPath("sqlite3"); err != nil {
		t.Skip("no sqlite3")
	}
	dir := t.TempDir()
	root := "/home/u/Projects/App"
	ws := "file://" + root
	t0 := time.Date(2026, 12, 19, 13, 0, 0, 0, time.UTC)
	makeDB(t, dir, "lead", ws, t0.Add(time.Hour), "", usageRow(100, 30, 0, 50, 20, 10), usageRow(10, 5, 0, 5, 3, 2), usageRow(1, 99, 0, 0, 1, 1))
	makeDB(t, dir, "sub", ws, t0.Add(2*time.Hour), "lead", usageRow(7, 3, 0, 2, 2, 1))
	makeDB(t, dir, "other", "file:///home/u/Projects/Other", t0.Add(time.Hour), "", usageRow(1, 1, 0, 0, 1, 0))
	makeDB(t, dir, "late", ws, t0.Add(9*time.Hour), "", usageRow(1, 1, 0, 0, 1, 0))
	if err := os.WriteFile(filepath.Join(dir, "empty.db"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	convs, st := scan([]string{dir}, root, t0, t0.Add(4*time.Hour))
	if len(convs) != 2 || st.found != 2 || st.rows != 3 || st.skipped != 1 {
		t.Fatalf("convs=%+v st=%+v", convs, st)
	}
	lead, sub := convs[0], convs[1]
	if lead.ID != "lead" || lead.Parent != "" || lead.Workspace != ws {
		t.Fatalf("lead %+v", lead)
	}
	if lead.Usage != (Usage{Input: 110, Output: 35, CacheRead: 55, Thinking: 23, Response: 12, Rows: 2}) {
		t.Fatalf("lead usage %+v", lead.Usage)
	}
	if sub.ID != "sub" || sub.Parent != "lead" || sub.Usage.Input != 7 {
		t.Fatalf("sub %+v", sub)
	}
	if want := "Antigravity conversations: 2 found, 3 rows decoded, 1 skipped"; st.note() != want {
		t.Fatalf("note %q", st.note())
	}
	if n := (scanStats{}).note(); n != "Antigravity conversations: not found" {
		t.Fatalf("empty note %q", n)
	}
	if n := (scanStats{noSQLite: true}).note(); n != "Antigravity conversations: unknown (no sqlite3)" {
		t.Fatalf("no sqlite note %q", n)
	}
}
