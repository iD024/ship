package host

import (
	"bytes"
	"testing"
)

func TestProtoWireTypes(t *testing.T) {
	// field 1 varint 300; field 2 bytes "hi"; field 3 fixed32 7; field 4 fixed64 9
	b := []byte{0x08, 0xAC, 0x02, 0x12, 0x02, 'h', 'i', 0x1D, 7, 0, 0, 0, 0x21, 9, 0, 0, 0, 0, 0, 0, 0}
	fs, err := parseFields(b)
	if err != nil || len(fs) != 4 {
		t.Fatalf("fields=%v err=%v", fs, err)
	}
	if fs[0].Num != 1 || fs[0].Varint != 300 {
		t.Fatalf("varint: %+v", fs[0])
	}
	if fs[1].Num != 2 || !bytes.Equal(fs[1].Bytes, []byte("hi")) {
		t.Fatalf("bytes: %+v", fs[1])
	}
	if fs[2].Wire != wire32 || fs[2].Varint != 7 || fs[3].Wire != wire64 || fs[3].Varint != 9 {
		t.Fatalf("fixed: %+v %+v", fs[2], fs[3])
	}
}

func TestProtoWireNestedAndHelpers(t *testing.T) {
	inner := []byte{0x08, 0x05, 0x12, 0x01, 'x'}
	b := append([]byte{0x0A, byte(len(inner))}, inner...)
	fs, err := parseFields(b)
	if err != nil {
		t.Fatal(err)
	}
	in, ok := sub(fs, 1)
	if !ok {
		t.Fatal("no nested message")
	}
	if v, ok := varintOf(in, 1); !ok || v != 5 {
		t.Fatalf("varint %d %v", v, ok)
	}
	if s := stringOf(in, 2); s != "x" {
		t.Fatalf("string %q", s)
	}
	if _, ok := sub(fs, 9); ok {
		t.Fatal("missing field found")
	}
}

func TestProtoWireMalformed(t *testing.T) {
	for name, b := range map[string][]byte{
		"truncated varint": {0x08, 0x80},
		"length past end":  {0x0A, 0x05, 'a'},
		"truncated fixed":  {0x1D, 1, 2},
		"group wire type":  {0x0B},
		"field zero":       {0x00, 0x01},
	} {
		if _, err := parseFields(b); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	if fs, err := parseFields(nil); err != nil || len(fs) != 0 {
		t.Errorf("empty: %v %v", fs, err)
	}
}
