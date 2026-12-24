package mcp

import (
	"testing"
	"time"
)

func TestM35DefaultRunWait(t *testing.T) {
	cases := []struct {
		purpose string
		wait    int
		want    time.Duration
	}{
		{"explore", 0, 30 * time.Second},
		{"check", 0, 45 * time.Second},
		{"green", 0, 45 * time.Second},
		{"", 0, 45 * time.Second},
		{"explore", 12, 12 * time.Second},
		{"explore", 500, 110 * time.Second},
	}
	for _, c := range cases {
		if got := runWait(c.purpose, c.wait); got != c.want {
			t.Errorf("%s/%d: %v want %v", c.purpose, c.wait, got, c.want)
		}
	}
}
