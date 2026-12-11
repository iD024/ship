// Package ids makes short, time-sortable identifiers such as it_01JX4M2K8Q7Z3W5N9P0R.
package ids

import (
	"crypto/rand"
	"strings"
	"time"
)

const alphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ" // Crockford base32

// New returns prefix + "_" + 10 time chars + 10 random chars.
func New(prefix string) string {
	return NewAt(prefix, time.Now())
}

// NewAt is New with an explicit time (tests).
func NewAt(prefix string, t time.Time) string {
	var b strings.Builder
	b.WriteString(prefix)
	b.WriteByte('_')
	ms := uint64(t.UnixMilli())
	var ts [10]byte
	for i := 9; i >= 0; i-- {
		ts[i] = alphabet[ms&31]
		ms >>= 5
	}
	b.Write(ts[:])
	var r [10]byte
	_, _ = rand.Read(r[:])
	for _, c := range r {
		b.WriteByte(alphabet[c&31])
	}
	return b.String()
}
