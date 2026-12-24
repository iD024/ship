package host

import (
	"errors"
)

// A minimal protobuf wire-format reader: enough to walk Antigravity's conversation
// metadata without a protobuf library.

// Wire types.
const (
	wireVarint = 0
	wire64     = 1
	wireBytes  = 2
	wire32     = 5
)

// Field is one decoded field. Varint holds the value of varint, 32-bit and 64-bit
// fields; Bytes holds the payload of a length-delimited field.
type Field struct {
	Num    int
	Wire   int
	Varint uint64
	Bytes  []byte
}

var errWire = errors.New("malformed protobuf")

func readVarint(b []byte) (uint64, int, error) {
	var v uint64
	for i := 0; i < len(b) && i < 10; i++ {
		v |= uint64(b[i]&0x7f) << (7 * uint(i))
		if b[i] < 0x80 {
			return v, i + 1, nil
		}
	}
	return 0, 0, errWire
}

// parseFields decodes every field of one message, in order. Groups are rejected.
func parseFields(b []byte) ([]Field, error) {
	var out []Field
	for len(b) > 0 {
		key, n, err := readVarint(b)
		if err != nil {
			return out, err
		}
		b = b[n:]
		f := Field{Num: int(key >> 3), Wire: int(key & 7)}
		if f.Num == 0 {
			return out, errWire
		}
		switch f.Wire {
		case wireVarint:
			f.Varint, n, err = readVarint(b)
			if err != nil {
				return out, err
			}
			b = b[n:]
		case wire64, wire32:
			size := 8
			if f.Wire == wire32 {
				size = 4
			}
			if len(b) < size {
				return out, errWire
			}
			for i := size - 1; i >= 0; i-- {
				f.Varint = f.Varint<<8 | uint64(b[i])
			}
			b = b[size:]
		case wireBytes:
			l, n, err := readVarint(b)
			if err != nil || l > uint64(len(b)-n) {
				return out, errWire
			}
			f.Bytes = b[n : n+int(l)]
			b = b[n+int(l):]
		default:
			return out, errWire
		}
		out = append(out, f)
	}
	return out, nil
}

// first returns the first field numbered num.
func first(fs []Field, num int) (Field, bool) {
	for _, f := range fs {
		if f.Num == num {
			return f, true
		}
	}
	return Field{}, false
}

// sub parses the length-delimited field num as a nested message.
func sub(fs []Field, num int) ([]Field, bool) {
	f, ok := first(fs, num)
	if !ok || f.Wire != wireBytes {
		return nil, false
	}
	in, err := parseFields(f.Bytes)
	if err != nil {
		return nil, false
	}
	return in, true
}

func varintOf(fs []Field, num int) (uint64, bool) {
	f, ok := first(fs, num)
	if !ok || f.Wire != wireVarint {
		return 0, false
	}
	return f.Varint, true
}

func stringOf(fs []Field, num int) string {
	f, ok := first(fs, num)
	if !ok || f.Wire != wireBytes {
		return ""
	}
	return string(f.Bytes)
}
