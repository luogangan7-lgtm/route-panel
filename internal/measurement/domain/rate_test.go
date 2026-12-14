package domain

import (
	"math"
	"testing"
	"time"
)

func TestMeasuredBitsPerSecond(t *testing.T) {
	for _, tc := range []struct {
		name    string
		payload uint64
		span    time.Duration
		want    uint64
		valid   bool
	}{
		{"download", 192_000_000, 4 * time.Second, 384_000_000, true},
		{"upload", 32_000_000, 4 * time.Second, 64_000_000, true},
		{"ten gigabits", 10_000_000_000, 8 * time.Second, 10_000_000_000, true},
		{"subsecond", 3, 250 * time.Millisecond, 96, true},
		{"fraction", 1, 3 * time.Second, 2, true},
		{"no bytes", 0, time.Second, 0, true},
		{"zero span", 8, 0, 0, false},
		{"backwards", 8, -time.Second, 0, false},
		{"exact maximum", math.MaxUint64, 8 * time.Second, math.MaxUint64, true},
		{"overflow", math.MaxUint64, time.Nanosecond, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := MeasuredBitsPerSecond(tc.payload, tc.span)
			if got != tc.want || (err == nil) != tc.valid {
				t.Fatalf("got %d, %v, want %d valid=%v", got, err, tc.want, tc.valid)
			}
		})
	}
}
