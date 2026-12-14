package domain

import (
	"errors"
	"math/bits"
	"time"
)

// MeasuredBitsPerSecond returns whole bits/s for one validated receive window.
func MeasuredBitsPerSecond(payload uint64, elapsed time.Duration) (uint64, error) {
	if elapsed <= 0 {
		return 0, errors.New("non-positive measurement duration")
	}
	high, low := bits.Mul64(payload, 8_000_000_000)
	if high >= uint64(elapsed) {
		return 0, errors.New("rate exceeds uint64")
	}
	rate, _ := bits.Div64(high, low, uint64(elapsed))
	return rate, nil
}
