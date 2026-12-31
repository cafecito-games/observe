// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package sketch

import (
	"math"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func exactQuantile(sorted []float64, q float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	if q <= 0 {
		return sorted[0]
	}
	if q >= 1 {
		return sorted[len(sorted)-1]
	}
	idx := int(math.Round(q * float64(len(sorted)-1)))
	return sorted[idx]
}

func TestDDSketchGameTickLatencyAccuracy(t *testing.T) {
	rng := rand.New(rand.NewPCG(42, 1337))
	sk := New()
	const sampleCount = 20000
	samples := make([]float64, 0, sampleCount)

	for range sampleCount {
		// Bimodal realistic 20Hz game-server tick distribution:
		// 95% normal ticks in [1ms, 18ms], 4% medium spikes in [18ms, 55ms], 1% GC/pathfinding spikes in [55ms, 120ms].
		roll := rng.Float64()
		var value float64
		switch {
		case roll < 0.95:
			value = 1.0 + rng.Float64()*17.0
		case roll < 0.99:
			value = 18.0 + rng.Float64()*37.0
		default:
			value = 55.0 + rng.Float64()*65.0
		}
		samples = append(samples, value)
		sk.Add(value)
	}

	assert.Equal(t, int64(sampleCount), sk.Count())
	slices.Sort(samples)

	for _, quantile := range []float64{0.0, 0.25, 0.50, 0.75, 0.90, 0.95, 0.99, 0.999, 1.0} {
		expected := exactQuantile(samples, quantile)
		actual := sk.Quantile(quantile)
		relErr := math.Abs(actual-expected) / expected
		assert.Lessf(t, relErr, 0.015, "q=%.3f expected=%.4f actual=%.4f relErr=%.4f", quantile, expected, actual, relErr)
	}

	encoded, err := sk.MarshalBinary()
	require.NoError(t, err)
	assert.Less(t, len(encoded), 1500)
}

func TestDDSketchMergeAssociativity(t *testing.T) {
	rng := rand.New(rand.NewPCG(99, 2026))
	sketchA := New()
	sketchB := New()
	sketchC := New()

	for range 3000 {
		sketchA.Add(1.0 + rng.Float64()*20.0)
		sketchB.Add(5.0 + rng.Float64()*60.0)
		sketchC.Add(-10.0 + rng.Float64()*130.0)
	}

	left := sketchA.Clone()
	left.Merge(sketchB)
	left.Merge(sketchC)

	rightBC := sketchB.Clone()
	rightBC.Merge(sketchC)
	right := sketchA.Clone()
	right.Merge(rightBC)

	assert.Equal(t, int64(9000), left.Count())
	assert.Equal(t, left.Count(), right.Count())

	for _, quantile := range []float64{0.0, 0.1, 0.5, 0.9, 0.95, 0.99, 1.0} {
		assert.InDelta(t, left.Quantile(quantile), right.Quantile(quantile), 1e-12)
	}

	leftBytes, err := left.MarshalBinary()
	require.NoError(t, err)
	rightBytes, err := right.MarshalBinary()
	require.NoError(t, err)
	assert.Equal(t, leftBytes, rightBytes)
}

func TestDDSketchBinaryRoundtrip(t *testing.T) {
	original := New()
	values := []float64{-250.5, -12.3, -0.001, 0, 0, 1e-12, 0.05, 4.2, 16.6, 48.9, 119.4}
	for _, value := range values {
		original.Add(value)
	}

	encoded, err := original.MarshalBinary()
	require.NoError(t, err)

	decoded := New()
	require.NoError(t, decoded.UnmarshalBinary(encoded))

	assert.Equal(t, original.Count(), decoded.Count())
	for _, quantile := range []float64{0.0, 0.1, 0.25, 0.5, 0.75, 0.9, 0.95, 0.99, 1.0} {
		assert.InDelta(t, original.Quantile(quantile), decoded.Quantile(quantile), 1e-12)
	}

	// Empty roundtrip.
	empty := New()
	emptyBytes, err := empty.MarshalBinary()
	require.NoError(t, err)
	assert.Len(t, emptyBytes, 2)

	decodedEmpty := New()
	decodedEmpty.Add(42)
	require.NoError(t, decodedEmpty.UnmarshalBinary(emptyBytes))
	assert.Equal(t, int64(0), decodedEmpty.Count())
	assert.Zero(t, decodedEmpty.Quantile(0.5))
}

func TestDDSketchEdgeCases(t *testing.T) {
	t.Run("empty", func(t *testing.T) {
		sk := New()
		assert.Equal(t, int64(0), sk.Count())
		assert.Zero(t, sk.Quantile(0))
		assert.Zero(t, sk.Quantile(0.5))
		assert.Zero(t, sk.Quantile(1))
	})

	t.Run("single value", func(t *testing.T) {
		for _, single := range []float64{-42.5, 0.0, 17.25} {
			sk := New()
			sk.Add(single)
			assert.Equal(t, int64(1), sk.Count())
			assert.InDelta(t, single, sk.Quantile(0), 1e-12)
			assert.InDelta(t, single, sk.Quantile(0.5), 1e-12)
			assert.InDelta(t, single, sk.Quantile(0.99), 1e-12)
			assert.InDelta(t, single, sk.Quantile(1), 1e-12)
		}
	})

	t.Run("zeros and negatives", func(t *testing.T) {
		sk := New()
		for index := -100; index <= 100; index++ {
			sk.Add(float64(index))
		}
		assert.Equal(t, int64(201), sk.Count())
		assert.InDelta(t, -100.0, sk.Quantile(0), 1e-12)
		assert.InDelta(t, 100.0, sk.Quantile(1), 1e-12)
		assert.InDelta(t, 0.0, sk.Quantile(0.5), 1.5)
		assert.InDelta(t, -50.0, sk.Quantile(0.25), 1.5)
		assert.InDelta(t, 50.0, sk.Quantile(0.75), 1.5)
	})

	t.Run("ignores NaN and Inf", func(t *testing.T) {
		sk := New()
		sk.Add(math.NaN())
		sk.Add(math.Inf(1))
		sk.Add(math.Inf(-1))
		assert.Equal(t, int64(0), sk.Count())
		sk.Add(10.0)
		assert.Equal(t, int64(1), sk.Count())
		assert.Zero(t, sk.Quantile(math.NaN()))
	})

	t.Run("bin collapsing cap 512", func(t *testing.T) {
		sk := New()
		// Span 20 orders of magnitude to exceed 512 logarithmic bins.
		for step := -400; step <= 600; step++ {
			exp := float64(step) * 0.02
			sk.Add(math.Pow(10, exp))
		}
		assert.LessOrEqual(t, len(sk.posBins)+len(sk.negBins), MaxBins)
		// High quantiles remain accurate after collapsing lowest bins.
		assert.InDelta(t, 1e12, sk.Quantile(1.0), 1e-3)
		p99 := sk.Quantile(0.99)
		expectedP99 := math.Pow(10, 11.8)
		assert.Less(t, math.Abs(p99-expectedP99)/expectedP99, 0.05)

		encoded, err := sk.MarshalBinary()
		require.NoError(t, err)
		decoded := New()
		require.NoError(t, decoded.UnmarshalBinary(encoded))
		assert.Equal(t, sk.Count(), decoded.Count())
	})

	t.Run("invalid binary payloads", func(t *testing.T) {
		sk := New()
		require.ErrorIs(t, sk.UnmarshalBinary(nil), ErrInvalidBinary)
		require.ErrorIs(t, sk.UnmarshalBinary([]byte{99, 0}), ErrInvalidBinary)
		require.ErrorIs(t, sk.UnmarshalBinary([]byte{1, 9}), ErrInvalidBinary)
		require.ErrorIs(t, sk.UnmarshalBinary([]byte{1, 1, 0, 0}), ErrInvalidBinary)
	})
}

func BenchmarkDDSketchAdd(b *testing.B) {
	sk := New()
	b.ResetTimer()
	for index := range b.N {
		sk.Add(1.0 + float64(index%120))
	}
}

func BenchmarkDDSketchMerge(b *testing.B) {
	left := New()
	right := New()
	for index := 1; index <= 200; index++ {
		left.Add(float64(index) * 0.5)
		right.Add(float64(index) * 0.6)
	}
	b.ResetTimer()
	for range b.N {
		merged := left.Clone()
		merged.Merge(right)
	}
}

func BenchmarkDDSketchMarshalUnmarshal(b *testing.B) {
	sk := New()
	for index := 1; index <= 200; index++ {
		sk.Add(float64(index) * 0.5)
	}
	b.ResetTimer()
	for range b.N {
		data, err := sk.MarshalBinary()
		if err != nil {
			b.Fatal(err)
		}
		var out DDSketch
		if err := out.UnmarshalBinary(data); err != nil {
			b.Fatal(err)
		}
	}
}

func TestDDSketchTwoSamplesQuantiles(t *testing.T) {
	sk := New()
	sk.Add(18.5)
	sk.Add(42.2)

	assert.InDelta(t, 18.5, sk.Quantile(0.50), 0.5)
	assert.InDelta(t, 42.2, sk.Quantile(0.95), 0.5)
	assert.InDelta(t, 42.2, sk.Quantile(0.99), 0.5)
}

func TestDDSketchHierarchicalEqualsFlatMerge(t *testing.T) {
	rng := rand.New(rand.NewPCG(590, 1440))

	t.Run("24-way hourly merge", func(t *testing.T) {
		hours := make([]*DDSketch, 24)
		for hour := range 24 {
			sk := New()
			for range 200 {
				// Wide dynamic range across hours to exercise bin collapsing as well.
				base := math.Pow(10, -2.0+float64(hour)*0.35)
				sk.Add(base * (1.0 + rng.Float64()*50.0))
			}
			hours[hour] = sk
		}

		flat := New()
		for _, sk := range hours {
			flat.Merge(sk)
		}

		// Hierarchical 4 x 6h -> 1d merge.
		hierarchical := New()
		for quarter := range 4 {
			qSketch := New()
			for offset := range 6 {
				qSketch.Merge(hours[quarter*6+offset])
			}
			hierarchical.Merge(qSketch)
		}

		flatBytes, err := flat.MarshalBinary()
		require.NoError(t, err)
		hierarchicalBytes, err := hierarchical.MarshalBinary()
		require.NoError(t, err)
		assert.Equal(t, flatBytes, hierarchicalBytes)
	})

	t.Run("1440-way 1m to 1h to 1d vs flat 1m to 1d", func(t *testing.T) {
		const (
			hoursPerDay   = 24
			minutesPerHr  = 60
			minutesPerDay = hoursPerDay * minutesPerHr
		)
		minutes := make([]*DDSketch, minutesPerDay)
		for minute := range minutesPerDay {
			sk := New()
			for range 20 {
				var value float64
				roll := rng.Float64()
				switch {
				case roll < 0.02:
					// Small low-tail values that force bin collapsing when combined with high spikes.
					value = 1e-4 * (1.0 + rng.Float64()*9.0)
				case roll < 0.95:
					value = 1.0 + rng.Float64()*40.0
				default:
					value = 100.0 + rng.Float64()*5000.0
				}
				sk.Add(value)
			}
			minutes[minute] = sk
		}

		flat1d := New()
		for _, sk := range minutes {
			flat1d.Merge(sk)
		}

		hierarchical1d := New()
		for hour := range hoursPerDay {
			hourSketch := New()
			for minute := range minutesPerHr {
				hourSketch.Merge(minutes[hour*minutesPerHr+minute])
			}
			hierarchical1d.Merge(hourSketch)
		}

		assert.Equal(t, flat1d.Count(), hierarchical1d.Count())
		for _, q := range []float64{0.0, 0.5, 0.95, 0.99, 1.0} {
			assert.Equal(t, math.Float64bits(flat1d.Quantile(q)), math.Float64bits(hierarchical1d.Quantile(q)))
		}

		flatBytes, err := flat1d.MarshalBinary()
		require.NoError(t, err)
		hierarchicalBytes, err := hierarchical1d.MarshalBinary()
		require.NoError(t, err)
		assert.Equal(t, flatBytes, hierarchicalBytes)
	})
}

func TestDDSketchMaxBinsEncodedSizeCeiling(t *testing.T) {
	sk := New()
	// Populate MaxBins distinct positive bins directly via exponentially spaced
	// values, each with a large count, to pin the worst-case encoded size ceiling.
	for i := range MaxBins + 64 {
		val := math.Pow(gamma, float64(i))
		sk.Add(val)
	}
	require.Equal(t, MaxBins, len(sk.posBins)+len(sk.negBins))

	// Inflate every populated bin count to a large multi-year sample count so
	// varint lengths reflect maximal realistic counts.
	var total int64
	for key := range sk.posBins {
		sk.posBins[key] = 10_000_000_000
		total += 10_000_000_000
	}
	sk.count = total

	encoded, err := sk.MarshalBinary()
	require.NoError(t, err)
	assert.Less(t, len(encoded), 5000, "MaxBins sketch encoded size must stay under 5000 bytes (got %d)", len(encoded))

	decoded := New()
	require.NoError(t, decoded.UnmarshalBinary(encoded))
	assert.Equal(t, sk.Count(), decoded.Count())
}
