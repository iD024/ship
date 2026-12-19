package engine

import (
	"strings"
	"testing"
	"time"
)

// Most tests call ship_next before their scripted Builder claims; keep the NO TOOLS
// re-invoke out of their way. The re-invoke tests below set it themselves.
func init() { reinvokeAfter = time.Hour }

func withReinvokeAfter(t *testing.T, d time.Duration) {
	t.Helper()
	old := reinvokeAfter
	reinvokeAfter = d
	t.Cleanup(func() { reinvokeAfter = old })
}

// 0.3.7 F8: a Builder that came back without claiming its packet (NO TOOLS) is invoked
// again by ship_next with the same message, up to twice; then the owner is asked.
func TestM37ReinvokeUnclaimedPacketThenAsk(t *testing.T) {
	withReinvokeAfter(t, 0)
	f := newConduct(t, partsCharter, true, twoParts()[:1])
	r := f.next(t, NextInput{})
	if r.Action != "invoke" || !strings.Contains(r.Next, "just call ship_next") {
		t.Fatalf("first: %+v", r)
	}
	for i := 1; i <= maxReinvokes; i++ {
		again := f.next(t, NextInput{})
		if again.Action != "invoke" || len(again.Invoke) != 1 || again.Invoke[0].Message != r.Invoke[0].Message {
			t.Fatalf("re-invoke %d: %+v", i, again)
		}
	}
	a := f.next(t, NextInput{})
	if a.Action != "ask" || !strings.Contains(a.Ask, "NO TOOLS") || !strings.Contains(a.Ask, "Restart") {
		t.Fatalf("after %d re-invokes: %+v", maxReinvokes, a)
	}
	st := stateOf(t, f.e, stateItemOf(t, f, "P1"))
	if n := len(st.Reinvoked[reTk.FindString(r.Invoke[0].Message)]); n != maxReinvokes {
		t.Fatalf("reinvokes recorded: %d", n)
	}
}

// A Builder that claimed its packet is working: ship_next waits and starts nothing.
func TestM37NoReinvokeWhenClaimed(t *testing.T) {
	withReinvokeAfter(t, 0)
	f := newConduct(t, partsCharter, true, twoParts()[:1])
	r := f.next(t, NextInput{})
	if _, err := f.b.BuilderPacket(ctx, reTk.FindString(r.Invoke[0].Message)); err != nil {
		t.Fatal(err)
	}
	if w := f.next(t, NextInput{}); w.Action != "wait" {
		t.Fatalf("claimed packet: %+v", w)
	}
}

// A packet invoked moments ago gets a short wait for its claim within the call.
func TestM37ReinvokeWaitsForAFreshClaim(t *testing.T) {
	withReinvokeAfter(t, 2*time.Second)
	f := newConduct(t, partsCharter, true, twoParts()[:1])
	r := f.next(t, NextInput{})
	go func() {
		time.Sleep(300 * time.Millisecond)
		f.b.BuilderPacket(ctx, reTk.FindString(r.Invoke[0].Message))
	}()
	if w := f.next(t, NextInput{}); w.Action != "wait" {
		t.Fatalf("a Builder that claims within the window must not be invoked again: %+v", w)
	}
}
