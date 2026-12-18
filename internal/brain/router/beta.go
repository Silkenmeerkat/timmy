package router

import (
	"math"
	"math/rand"
)

// gamma draws from Gamma(shape, 1) using Marsaglia and Tsang's method
// (ACM TOMS 26(3), 2000). It requires shape >= 1, which always holds here
// because every posterior is Beta(1+successes, 1+failures). All randomness
// comes from rng so a seeded rng gives a reproducible stream.
func gamma(rng *rand.Rand, shape float64) float64 {
	d := shape - 1.0/3.0
	c := 1 / math.Sqrt(9*d)
	for {
		x := rng.NormFloat64()
		v := 1 + c*x
		if v <= 0 {
			continue
		}
		v = v * v * v
		u := 1 - rng.Float64() // (0, 1], so log(u) is finite
		x2 := x * x
		if u < 1-0.0331*x2*x2 { // cheap squeeze
			return d * v
		}
		if math.Log(u) < 0.5*x2+d*(1-v+math.Log(v)) {
			return d * v
		}
	}
}

// beta draws from Beta(a, b) as X/(X+Y) with X~Gamma(a), Y~Gamma(b).
func beta(rng *rand.Rand, a, b float64) float64 {
	x := gamma(rng, a)
	y := gamma(rng, b)
	return x / (x + y)
}
