// Package rng is mulberry32: small, fast, seedable, and the same sequence on every platform.
package rng

type Rand struct{ s uint32 }

func New(seed uint32) *Rand { return &Rand{s: seed} }

func (r *Rand) Uint32() uint32 {
	r.s += 0x6D2B79F5
	t := r.s
	t = (t ^ (t >> 15)) * (t | 1)
	t = (t + (t^(t>>7))*(t|61)) ^ t
	return t ^ (t >> 14)
}

// Float returns a value in [0, 1).
func (r *Rand) Float() float64 { return float64(r.Uint32()) / 4294967296.0 }

// Intn returns a value in [0, n).
func (r *Rand) Intn(n int) int { return int(r.Float() * float64(n)) }

// Weighted picks an index from a cumulative weight table (last value is the total).
func (r *Rand) Weighted(cum []float64) int {
	x := r.Float() * cum[len(cum)-1]
	lo, hi := 0, len(cum)-1
	for lo < hi {
		m := (lo + hi) / 2
		if cum[m] > x {
			hi = m
		} else {
			lo = m + 1
		}
	}
	return lo
}

func Cumulative(w []float64) []float64 {
	c := make([]float64, len(w))
	s := 0.0
	for i, v := range w {
		s += v
		c[i] = s
	}
	return c
}
