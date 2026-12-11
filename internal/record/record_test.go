package record

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func newLog(t *testing.T) *Log {
	l, err := Open(t.TempDir(), "it_TEST")
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func TestAppendAndVerifyChain(t *testing.T) {
	l := newLog(t)
	w, _, err := l.Acquire("s1", "lead", os.Getpid(), time.Minute, false)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		if _, err := l.Append(w, "note", "sn_x", map[string]int{"i": i}); err != nil {
			t.Fatal(err)
		}
	}
	evs, rec, err := l.Events()
	if err != nil || rec != nil {
		t.Fatal(err, rec)
	}
	if len(evs) != 6 || evs[0].Kind != "lease_acquired" || evs[5].Seq != 6 || evs[5].Prev != evs[4].Hash {
		t.Fatalf("bad chain: %+v", evs)
	}
}

func TestTornLastLineIsRecovered(t *testing.T) {
	l := newLog(t)
	w, _, _ := l.Acquire("s1", "lead", os.Getpid(), time.Minute, false)
	l.Append(w, "note", "", map[string]string{"a": "b"})
	f, _ := os.OpenFile(filepath.Join(l.Dir, "events.jsonl"), os.O_APPEND|os.O_WRONLY, 0)
	f.WriteString(`{"schema":"ship.event/1","id":"ev_torn","se`)
	f.Close()
	evs, rec, err := l.Events()
	if err != nil || rec == nil || len(evs) != 2 {
		t.Fatalf("evs=%d rec=%v err=%v", len(evs), rec, err)
	}
	// After repair, appends continue the chain.
	if _, err := l.Append(w, "note", "", nil); err != nil {
		t.Fatal(err)
	}
	evs, rec, err = l.Events()
	if err != nil || rec != nil || len(evs) != 3 {
		t.Fatalf("evs=%d rec=%v err=%v", len(evs), rec, err)
	}
}

func TestCorruptMiddleLineIsAnError(t *testing.T) {
	l := newLog(t)
	w, _, _ := l.Acquire("s1", "lead", os.Getpid(), time.Minute, false)
	l.Append(w, "note", "", nil)
	l.Append(w, "note", "", nil)
	p := filepath.Join(l.Dir, "events.jsonl")
	b, _ := os.ReadFile(p)
	b[10] = 'X' // damage first line
	os.WriteFile(p, b, 0o600)
	if _, _, err := l.Events(); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("want ErrCorrupt, got %v", err)
	}
}

func TestLeaseHeldThenTakeoverFencesOldWriter(t *testing.T) {
	l := newLog(t)
	a, _, err := l.Acquire("A", "lead", os.Getpid(), time.Minute, false)
	if err != nil {
		t.Fatal(err)
	}
	var held *LeaseHeldError
	if _, _, err := l.Acquire("B", "lead", os.Getpid(), time.Minute, false); !errors.As(err, &held) {
		t.Fatalf("want LeaseHeldError, got %v", err)
	}
	b, took, err := l.Acquire("B", "lead", os.Getpid(), time.Minute, true)
	if err != nil || !took || b.Epoch != a.Epoch+1 {
		t.Fatalf("takeover: %+v %v %v", b, took, err)
	}
	if _, err := l.Append(a, "note", "", nil); !errors.Is(err, ErrStaleWriter) {
		t.Fatalf("old writer must be fenced, got %v", err)
	}
	if _, err := l.Append(b, "note", "", nil); err != nil {
		t.Fatal(err)
	}
}

func TestExpiredLeaseCanBeTaken(t *testing.T) {
	l := newLog(t)
	now := time.Now()
	l.Now = func() time.Time { return now }
	a, _, _ := l.Acquire("A", "lead", os.Getpid(), time.Minute, false)
	now = now.Add(2 * time.Minute)
	b, took, err := l.Acquire("B", "lead", os.Getpid(), time.Minute, false)
	if err != nil || took || b.Epoch <= a.Epoch {
		t.Fatalf("%+v %v %v", b, took, err)
	}
	if _, err := l.Append(a, "note", "", nil); !errors.Is(err, ErrStaleWriter) {
		t.Fatalf("want stale, got %v", err)
	}
}

func TestDeadOwnerLeaseCanBeTaken(t *testing.T) {
	l := newLog(t)
	c := exec.Command("true")
	c.Run()
	deadPID := c.Process.Pid
	if _, _, err := l.Acquire("A", "lead", deadPID, time.Hour, false); err != nil {
		t.Fatal(err)
	}
	if _, _, err := l.Acquire("B", "lead", os.Getpid(), time.Hour, false); err != nil {
		t.Fatalf("dead owner should not block: %v", err)
	}
}

func TestSameSessionRenewKeepsEpoch(t *testing.T) {
	l := newLog(t)
	a, _, _ := l.Acquire("A", "lead", os.Getpid(), time.Minute, false)
	a2, _, _ := l.Acquire("A", "lead", os.Getpid(), time.Minute, false)
	if a.Epoch != a2.Epoch {
		t.Fatalf("renew changed epoch %d -> %d", a.Epoch, a2.Epoch)
	}
}

func TestConcurrentAppendsStayChained(t *testing.T) {
	l := newLog(t)
	w, _, _ := l.Acquire("A", "lead", os.Getpid(), time.Minute, false)
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); l.Append(w, "note", "", nil) }()
	}
	wg.Wait()
	evs, rec, err := l.Events()
	if err != nil || rec != nil || len(evs) != 21 {
		t.Fatalf("evs=%d rec=%v err=%v", len(evs), rec, err)
	}
}

func TestReviewerDecisionsSerialized(t *testing.T) {
	log := newLog(t)
	if _, err := log.AppendSide("reader", "reviewer", "review_packet_fetched", "snap", nil); err != nil {
		t.Fatal(err)
	}
	results := make(chan error, 2)
	for _, name := range []string{"one", "two"} {
		go func() {
			_, err := log.AppendSideAt(0, name, "reviewer", "review_submitted", "snap", nil)
			results <- err
		}()
	}
	first, second := <-results, <-results
	if first != nil {
		first, second = second, first
	}
	if first != nil || !errors.Is(second, ErrDecisionChanged) {
		t.Fatalf("concurrent verdicts: %v %v", first, second)
	}
}
