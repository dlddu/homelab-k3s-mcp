package mcp

import (
	"testing"
	"time"
)

// The cap only moves when a deployment writes a positive Go duration; every other
// input keeps defaultSessionCreateWait, so the visible behaviour of session_create
// is unchanged for deployments that do not configure it.
func TestSessionCreateWaitFromEnv(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want time.Duration
	}{
		{"unset keeps the default", "", 0},
		{"blank keeps the default", "   ", 0},
		{"seconds", "1s", time.Second},
		{"milliseconds", "500ms", 500 * time.Millisecond},
		{"padded", " 2s ", 2 * time.Second},
		{"a bare number is not a duration", "1", 0},
		{"a unitless value is refused", "abc", 0},
		{"zero is refused", "0s", 0},
		{"a negative value is refused", "-1s", 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := SessionCreateWaitFromEnv(tc.raw); got != tc.want {
				t.Fatalf("SessionCreateWaitFromEnv(%q) = %s, want %s", tc.raw, got, tc.want)
			}
		})
	}
}
