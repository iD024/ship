package engine

import (
	"testing"
)

// Up to 0.3.12 SHIP ticked proven tasks in the plan file, and such files are still around.

func TestM36PlanHashIgnoresCheckboxState(t *testing.T) {
	t.Parallel()
	a := []byte("x\n- [ ] T1 one\n- [x] T2 two\ny\n")
	b := []byte("x\n- [x] T1 one\n- [ ] T2 two\ny\n")
	c := []byte("x\n- [x] T1 one\n- [ ] T2 changed\ny\n")
	if planHash(a) != planHash(b) || planHash(a) == planHash(c) {
		t.Fatal("hash must ignore only the box")
	}
}
