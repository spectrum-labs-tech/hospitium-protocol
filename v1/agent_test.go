// SPDX-License-Identifier: Apache-2.0

package v1

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestAuthorizeOpen(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	at := func(d time.Duration) *time.Time { v := now.Add(d); return &v }
	cases := []struct {
		name  string
		until *time.Time
		want  bool
	}{
		{"no window", nil, false},
		{"open", at(5 * time.Minute), true},
		{"closes exactly now", at(0), false},
		{"closed", at(-time.Second), false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			if got := (DeviceAssignment{AuthorizeUntil: c.until}).AuthorizeOpen(now); got != c.want {
				t.Fatalf("got %v, want %v", got, c.want)
			}
		})
	}
}

// Additive within v1: an assignment without a window encodes as it did before the field existed.
func TestAuthorizeUntilIsOmittedWhenUnset(t *testing.T) {
	t.Parallel()
	b, err := json.Marshal(DeviceAssignment{DeviceID: 1})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "authorize_until") {
		t.Fatalf("unset window was encoded: %s", b)
	}
}
