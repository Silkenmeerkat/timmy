package router

import (
	"math"
	"math/rand"
	"testing"
)

func newRNG(seed int64) *rand.Rand { return rand.New(rand.NewSource(seed)) }

func meanVar(xs []float64) (mean, variance float64) {
	for _, x := range xs {
		mean += x
	}
	mean /= float64(len(xs))
	for _, x := range xs {
		variance += (x - mean) * (x - mean)
	}
	variance /= float64(len(xs) - 1)
	return mean, variance
}

func near(got, want, relTol float64) bool { return math.Abs(got-want) <= relTol*math.Abs(want) }

// Gamma(k, 1) has mean k and variance k.
func TestGammaMeanAndVariance(t *testing.T) {
	const n = 200000
	for _, shape := range []float64{1, 1.5, 2, 5.5, 40} {
		rng := newRNG(42)
		xs := make([]float64, n)
		for i := range xs {
			xs[i] = gamma(rng, shape)
			if xs[i] <= 0 {
				t.Fatalf("gamma(%v) returned non-positive %v", shape, xs[i])
			}
		}
		m, v := meanVar(xs)
		if !near(m, shape, 0.02) {
			t.Errorf("shape %v: mean = %v, want about %v", shape, m, shape)
		}
		if !near(v, shape, 0.04) {
			t.Errorf("shape %v: variance = %v, want about %v", shape, v, shape)
		}
	}
}

// Beta(a, b) has mean a/(a+b) and variance ab/((a+b)^2 (a+b+1)).
func TestBetaMeanAndVariance(t *testing.T) {
	const n = 200000
	for _, p := range [][2]float64{{1, 1}, {2, 5}, {30, 10}, {1, 20}} {
		a, b := p[0], p[1]
		rng := newRNG(7)
		xs := make([]float64, n)
		for i := range xs {
			xs[i] = beta(rng, a, b)
			if xs[i] < 0 || xs[i] > 1 {
				t.Fatalf("beta(%v,%v) out of [0,1]: %v", a, b, xs[i])
			}
		}
		wantM := a / (a + b)
		wantV := a * b / ((a + b) * (a + b) * (a + b + 1))
		m, v := meanVar(xs)
		if !near(m, wantM, 0.02) {
			t.Errorf("beta(%v,%v): mean = %v, want about %v", a, b, m, wantM)
		}
		if !near(v, wantV, 0.05) {
			t.Errorf("beta(%v,%v): variance = %v, want about %v", a, b, v, wantV)
		}
	}
}

func TestGammaIsDeterministicForASeed(t *testing.T) {
	a, b := newRNG(1), newRNG(1)
	for i := 0; i < 100; i++ {
		if x, y := gamma(a, 3), gamma(b, 3); x != y {
			t.Fatalf("draw %d differs: %v vs %v", i, x, y)
		}
	}
}
