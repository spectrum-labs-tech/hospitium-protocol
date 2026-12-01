// SPDX-License-Identifier: Apache-2.0

package v1

import (
	"encoding/json"
	"slices"
	"testing"
	"time"
)

func TestEmergencyCode(t *testing.T) {
	t.Parallel()
	secret := []byte("0123456789abcdef0123456789abcdef")
	for length := 4; length <= 8; length++ {
		seen := map[string]bool{}
		for period := int64(0); period < 500; period++ {
			c := EmergencyCode(secret, period, length)
			if len(c) != length {
				t.Fatalf("length %d period %d: got %q", length, period, c)
			}
			if c[0] == '0' {
				t.Fatalf("length %d period %d: %q starts with zero", length, period, c)
			}
			for _, r := range c {
				if r < '0' || r > '9' {
					t.Fatalf("%q is not all digits", c)
				}
			}
			if c != EmergencyCode(secret, period, length) {
				t.Fatalf("period %d: not deterministic", period)
			}
			seen[c] = true
		}
		// 500 draws from at least 9,000 codes: nearly all distinct, or the period isn't mixed in.
		if len(seen) < 450 {
			t.Errorf("length %d: only %d distinct codes in 500 periods", length, len(seen))
		}
	}
	if a, b := EmergencyCode(secret, 7, 6), EmergencyCode([]byte("another secret, same period....."), 7, 6); a == b {
		t.Errorf("two secrets gave the same code %q", a)
	}
	for name, c := range map[string]string{
		"no secret": EmergencyCode(nil, 1, 6),
		"too short": EmergencyCode(secret, 1, 3),
		"too long":  EmergencyCode(secret, 1, 11),
	} {
		if c != "" {
			t.Errorf("%s: got %q, want none", name, c)
		}
	}
}

func TestEmergencyPeriodsAt(t *testing.T) {
	t.Parallel()
	const week = 7 * 24 * 60 * 60
	start := time.Unix(100*week, 0)
	cases := []struct {
		name   string
		at     time.Time
		period int64
		want   []int64
	}{
		{"mid period", start.Add(72 * time.Hour), week, []int64{100}},
		{"just rotated: the last one still works", start.Add(time.Hour), week, []int64{100, 99}},
		{"a day after rotating: the last one is gone", start.Add(24 * time.Hour), week, []int64{100}},
		{"a day before rotating: the next one is ready", start.Add(6 * 24 * time.Hour), week, []int64{100, 101}},
		{"a period too short to overlap keeps one code", start, 2 * EmergencyOverlapSeconds, []int64{350}},
		{"no period", start, 0, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			if got := EmergencyPeriodsAt(c.at, c.period); !slices.Equal(got, c.want) {
				t.Errorf("got %v, want %v", got, c.want)
			}
		})
	}
}

func TestAccessOpen(t *testing.T) {
	t.Parallel()
	from := time.Date(2027, 1, 8, 19, 0, 0, 0, time.UTC)
	s := AccessStay{AccessFrom: from, AccessUntil: from.Add(48 * time.Hour)}
	for name, c := range map[string]struct {
		at   time.Time
		want bool
	}{
		"before":        {from.Add(-time.Second), false},
		"at the start":  {from, true},
		"during":        {from.Add(time.Hour), true},
		"at the end":    {from.Add(48 * time.Hour), false},
		"after the end": {from.Add(49 * time.Hour), false},
	} {
		if got := s.AccessOpen(c.at); got != c.want {
			t.Errorf("%s: got %v, want %v", name, got, c.want)
		}
	}
}

// A schedule must never grow a field that could carry who the guest is.
func TestScheduleCarriesNoGuestData(t *testing.T) {
	t.Parallel()
	b, err := json.Marshal(AccessSchedule{Stays: []AccessStay{{StayID: 1, Code: "482913"}}})
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	stay := m["stays"].([]any)[0].(map[string]any)
	allowed := []string{"stay_id", "unit_ids", "check_in", "check_out", "access_from", "access_until", "code", "slots"}
	for k := range stay {
		if !slices.Contains(allowed, k) {
			t.Errorf("a stay carries %q; a schedule holds an ID, units, times and a code, nothing else", k)
		}
	}
}
