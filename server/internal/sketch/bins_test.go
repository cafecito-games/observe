// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package sketch

import (
	"encoding/binary"
	"math"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func assertDistributionInvariants(t *testing.T, sk *DDSketch, dist Distribution) {
	t.Helper()

	assert.Equal(t, sk.Count(), dist.Count)
	assert.InDelta(t, RelativeAccuracy, dist.RelativeAccuracy, 1e-15)
	assert.NotNil(t, dist.Bins)

	if sk.Count() == 0 {
		assert.Empty(t, dist.Bins)
		assert.Zero(t, dist.Min)
		assert.Zero(t, dist.Max)
		return
	}

	assert.Equal(t, math.Float64bits(sk.Quantile(0)), math.Float64bits(dist.Min))
	assert.Equal(t, math.Float64bits(sk.Quantile(1)), math.Float64bits(dist.Max))
	assert.False(t, math.IsNaN(dist.Min) || math.IsInf(dist.Min, 0))
	assert.False(t, math.IsNaN(dist.Max) || math.IsInf(dist.Max, 0))
	assert.LessOrEqual(t, dist.Min, dist.Max)
	require.NotEmpty(t, dist.Bins)
	assert.LessOrEqual(t, len(dist.Bins), MaxBins+1)

	assert.Equal(t, math.Float64bits(dist.Min), math.Float64bits(dist.Bins[0].Lower))
	assert.Equal(t, math.Float64bits(dist.Max), math.Float64bits(dist.Bins[len(dist.Bins)-1].Upper))

	var total int64
	for index, bin := range dist.Bins {
		assert.Positive(t, bin.Count, "bin %d must have positive count", index)
		assert.False(t, math.IsNaN(bin.Lower) || math.IsInf(bin.Lower, 0), "bin %d lower must be finite", index)
		assert.False(t, math.IsNaN(bin.Upper) || math.IsInf(bin.Upper, 0), "bin %d upper must be finite", index)
		assert.LessOrEqual(t, bin.Lower, bin.Upper, "bin %d bounds must not be inverted", index)
		assert.GreaterOrEqual(t, bin.Lower, dist.Min, "bin %d lower below observed min", index)
		assert.LessOrEqual(t, bin.Upper, dist.Max, "bin %d upper above observed max", index)
		if index > 0 {
			assert.LessOrEqual(t, dist.Bins[index-1].Upper, bin.Lower, "bin %d overlaps previous bin", index)
		}
		total += bin.Count
	}
	assert.Equal(t, dist.Count, total)
}

func TestDDSketchDistributionEmptyAndNil(t *testing.T) {
	t.Parallel()

	var nilSketch *DDSketch
	nilDist, err := nilSketch.Distribution()
	require.NoError(t, err)
	assert.Equal(t, int64(0), nilDist.Count)
	assert.InDelta(t, RelativeAccuracy, nilDist.RelativeAccuracy, 1e-15)
	assert.NotNil(t, nilDist.Bins)
	assert.Empty(t, nilDist.Bins)

	empty := New()
	emptyDist, err := empty.Distribution()
	require.NoError(t, err)
	assertDistributionInvariants(t, empty, emptyDist)
}

func TestDDSketchDistributionSingleAndRepeatedValues(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name  string
		value float64
		count int
	}{
		{name: "positive", value: 17.25, count: 1},
		{name: "repeated positive", value: 42.5, count: 7},
		{name: "negative", value: -99.125, count: 3},
		{name: "zero", value: 0.0, count: 5},
		{name: "near-zero positive", value: 5e-10, count: 2},
		{name: "near-zero negative", value: -5e-10, count: 2},
		{name: "positive min indexable boundary", value: minIndexableValue, count: 4},
		{name: "negative min indexable boundary", value: -minIndexableValue, count: 4},
		{name: "max float64", value: math.MaxFloat64, count: 2},
		{name: "negative max float64", value: -math.MaxFloat64, count: 2},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			sk := New()
			for range tc.count {
				sk.Add(tc.value)
			}

			dist, err := sk.Distribution()
			require.NoError(t, err)
			assertDistributionInvariants(t, sk, dist)
			require.Len(t, dist.Bins, 1)
			assert.Equal(t, math.Float64bits(tc.value), math.Float64bits(dist.Bins[0].Lower))
			assert.Equal(t, math.Float64bits(tc.value), math.Float64bits(dist.Bins[0].Upper))
			assert.Equal(t, int64(tc.count), dist.Bins[0].Count)
		})
	}
}

func TestDDSketchDistributionSignsAndNearZero(t *testing.T) {
	t.Parallel()

	t.Run("positive with near-zero boundary", func(t *testing.T) {
		t.Parallel()

		sk := New()
		sk.Add(0.0)
		sk.Add(0.0)
		sk.Add(5e-10)
		sk.Add(minIndexableValue)
		sk.Add(10.0)
		sk.Add(25.0)

		dist, err := sk.Distribution()
		require.NoError(t, err)
		assertDistributionInvariants(t, sk, dist)
		require.GreaterOrEqual(t, len(dist.Bins), 3)

		// First bin is the near-zero bin clamped on the left to observed min (0.0).
		assert.Zero(t, dist.Bins[0].Lower)
		assert.InDelta(t, minIndexableValue, dist.Bins[0].Upper, 1e-18)
		assert.Equal(t, int64(3), dist.Bins[0].Count)
		// Next bin starts at or above minIndexableValue, never overlapping zero bin.
		assert.GreaterOrEqual(t, dist.Bins[1].Lower, minIndexableValue)
	})

	t.Run("negative with near-zero boundary", func(t *testing.T) {
		t.Parallel()

		sk := New()
		sk.Add(-25.0)
		sk.Add(-10.0)
		sk.Add(-minIndexableValue)
		sk.Add(-5e-10)
		sk.Add(0.0)

		dist, err := sk.Distribution()
		require.NoError(t, err)
		assertDistributionInvariants(t, sk, dist)

		// Last bin is the near-zero bin clamped on the right to observed max (0.0).
		lastBin := dist.Bins[len(dist.Bins)-1]
		assert.InDelta(t, -minIndexableValue, lastBin.Lower, 1e-18)
		assert.Zero(t, lastBin.Upper)
		assert.Equal(t, int64(2), lastBin.Count)
		prevBin := dist.Bins[len(dist.Bins)-2]
		assert.LessOrEqual(t, prevBin.Upper, -minIndexableValue)
	})

	t.Run("mixed sign with explicit zero bin", func(t *testing.T) {
		t.Parallel()

		sk := New()
		for _, value := range []float64{-100.0, -5.0, -minIndexableValue, -1e-12, 0.0, 1e-12, minIndexableValue, 5.0, 100.0} {
			sk.Add(value)
		}

		dist, err := sk.Distribution()
		require.NoError(t, err)
		assertDistributionInvariants(t, sk, dist)

		// Locate the explicit near-zero bin.
		foundZero := false
		for _, bin := range dist.Bins {
			if bin.Lower == -minIndexableValue && bin.Upper == minIndexableValue {
				foundZero = true
				assert.Equal(t, int64(3), bin.Count)
			}
		}
		assert.True(t, foundZero, "expected explicit near-zero bin [-1e-9, 1e-9]")
	})

	t.Run("mixed sign without zero bin", func(t *testing.T) {
		t.Parallel()

		sk := New()
		for _, value := range []float64{-50.0, -10.0, -1.0, 1.0, 10.0, 50.0} {
			sk.Add(value)
		}

		dist, err := sk.Distribution()
		require.NoError(t, err)
		assertDistributionInvariants(t, sk, dist)
		for _, bin := range dist.Bins {
			assert.False(t, bin.Lower < 0 && bin.Upper > 0, "no bin should cross zero when zeroCount is 0")
		}
	})
}

func TestDDSketchDistributionCollapsedFloorBins(t *testing.T) {
	t.Parallel()

	t.Run("collapsed positive floor covers full observed range", func(t *testing.T) {
		t.Parallel()

		sk := New()
		for step := -400; step <= 600; step++ {
			sk.Add(math.Pow(10, float64(step)*0.02))
		}
		require.LessOrEqual(t, len(sk.posBins), MaxBins)

		dist, err := sk.Distribution()
		require.NoError(t, err)
		assertDistributionInvariants(t, sk, dist)
		require.Len(t, dist.Bins, len(sk.posBins))

		// First bin is the collapsed floor bin and must reach down to the observed min (1e-8)
		// and contain all collapsed samples rather than only one logarithmic step.
		assert.Equal(t, math.Float64bits(math.Pow(10, -8)), math.Float64bits(dist.Bins[0].Lower))
		assert.Greater(t, dist.Bins[0].Count, int64(1))
		assert.Greater(t, dist.Bins[0].Upper, dist.Bins[0].Lower*1000)
	})

	t.Run("collapsed negative floor covers full observed range", func(t *testing.T) {
		t.Parallel()

		sk := New()
		for step := -400; step <= 600; step++ {
			sk.Add(-math.Pow(10, float64(step)*0.02))
		}
		require.LessOrEqual(t, len(sk.negBins), MaxBins)

		dist, err := sk.Distribution()
		require.NoError(t, err)
		assertDistributionInvariants(t, sk, dist)
		require.Len(t, dist.Bins, len(sk.negBins))

		// Last bin (closest to zero) is the collapsed negative floor bin and must reach up
		// to the observed max (-1e-8) while holding all collapsed low-magnitude negative samples.
		lastBin := dist.Bins[len(dist.Bins)-1]
		assert.Equal(t, math.Float64bits(-math.Pow(10, -8)), math.Float64bits(lastBin.Upper))
		assert.Greater(t, lastBin.Count, int64(1))
		assert.Less(t, lastBin.Lower, lastBin.Upper*1000)
	})

	t.Run("collapsed mixed sign with zero", func(t *testing.T) {
		t.Parallel()

		sk := New()
		sk.Add(0.0)
		sk.Add(0.0)
		for step := -400; step <= 600; step++ {
			magnitude := math.Pow(10, float64(step)*0.02)
			sk.Add(magnitude)
			sk.Add(-magnitude)
		}

		dist, err := sk.Distribution()
		require.NoError(t, err)
		assertDistributionInvariants(t, sk, dist)
		assert.LessOrEqual(t, len(dist.Bins), MaxBins+1)
	})
}

func TestDDSketchDistributionReadOnlyAndMarshalRoundtrip(t *testing.T) {
	t.Parallel()

	sk := New()
	values := []float64{-250.5, -12.3, -0.001, 0, 0, 1e-12, 0.05, 4.2, 16.6, 48.9, 119.4}
	for _, value := range values {
		sk.Add(value)
	}

	beforeBytes, err := sk.MarshalBinary()
	require.NoError(t, err)

	firstDist, err := sk.Distribution()
	require.NoError(t, err)
	assertDistributionInvariants(t, sk, firstDist)

	// Mutating the returned slice must not mutate the sketch or subsequent projections.
	firstDist.Bins[0].Count = 999999
	firstDist.Bins[0].Lower = -999999

	afterBytes, err := sk.MarshalBinary()
	require.NoError(t, err)
	assert.Equal(t, beforeBytes, afterBytes)

	secondDist, err := sk.Distribution()
	require.NoError(t, err)
	assertDistributionInvariants(t, sk, secondDist)
	assert.NotEqual(t, int64(999999), secondDist.Bins[0].Count)

	decoded := New()
	require.NoError(t, decoded.UnmarshalBinary(beforeBytes))
	decodedDist, err := decoded.Distribution()
	require.NoError(t, err)
	assert.Equal(t, secondDist, decodedDist)
}

func TestDDSketchDistributionMergeOrderIndependence(t *testing.T) {
	t.Parallel()

	orders := [][3]int{
		{0, 1, 2},
		{0, 2, 1},
		{1, 0, 2},
		{1, 2, 0},
		{2, 0, 1},
		{2, 1, 0},
	}

	t.Run("exact bin parity within bin cap", func(t *testing.T) {
		t.Parallel()

		rng := rand.New(rand.NewPCG(77, 2026))
		parts := []*DDSketch{New(), New(), New()}
		for range 1500 {
			parts[0].Add(1.0 + rng.Float64()*20.0)
			parts[1].Add(5.0 + rng.Float64()*60.0)
			parts[2].Add(-10.0 + rng.Float64()*130.0)
			if rng.Float64() < 0.1 {
				parts[2].Add(0.0)
			}
		}

		var baseline Distribution
		for orderIndex, order := range orders {
			merged := parts[order[0]].Clone()
			merged.Merge(parts[order[1]])
			merged.Merge(parts[order[2]])

			dist, err := merged.Distribution()
			require.NoError(t, err)
			assertDistributionInvariants(t, merged, dist)

			if orderIndex == 0 {
				baseline = dist
			} else {
				assert.Equal(t, baseline, dist, "merge order %v produced different distribution", order)
			}
		}
	})

	t.Run("collapsed positive sketches remain associative across merge orders", func(t *testing.T) {
		t.Parallel()

		// Dense positive ranges spanning >512 bins so every merge triggers collapse.
		parts := []*DDSketch{New(), New(), New()}
		for step := range 300 {
			parts[0].Add(math.Pow(gamma, float64(step)))
			parts[1].Add(math.Pow(gamma, float64(step+200)))
			parts[2].Add(math.Pow(gamma, float64(step+400)))
		}

		var baseline Distribution
		for orderIndex, order := range orders {
			merged := parts[order[0]].Clone()
			merged.Merge(parts[order[1]])
			merged.Merge(parts[order[2]])

			dist, err := merged.Distribution()
			require.NoError(t, err)
			assertDistributionInvariants(t, merged, dist)

			if orderIndex == 0 {
				baseline = dist
			} else {
				assert.Equal(t, baseline, dist, "merge order %v produced different collapsed distribution", order)
			}
		}
	})
}

func TestDDSketchDistributionRandomizedProperties(t *testing.T) {
	t.Parallel()

	rng := rand.New(rand.NewPCG(12345, 67890))
	for trial := range 60 {
		sk := New()
		sampleCount := 1 + rng.IntN(800)
		mode := trial % 6
		for range sampleCount {
			var value float64
			switch mode {
			case 0: // Positive bimodal latency
				if rng.Float64() < 0.7 {
					value = 2.0 + rng.Float64()*8.0
				} else {
					value = 80.0 + rng.Float64()*40.0
				}
			case 1: // Negative range
				value = -(0.01 + rng.Float64()*500.0)
			case 2: // Mixed sign with zeros
				roll := rng.Float64()
				switch {
				case roll < 0.15:
					value = 0.0
				case roll < 0.25:
					value = (rng.Float64()*2 - 1) * 5e-10
				case roll < 0.6:
					value = -math.Exp(rng.Float64()*12 - 6)
				default:
					value = math.Exp(rng.Float64()*12 - 6)
				}
			case 3: // Wide positive dynamic range triggering collapse
				value = math.Pow(10, -8+rng.Float64()*22)
			case 4: // Wide negative dynamic range triggering collapse
				value = -math.Pow(10, -8+rng.Float64()*22)
			case 5: // Boundary values around gamma^k and extreme floats
				switch rng.IntN(5) {
				case 0:
					value = math.Pow(gamma, float64(rng.IntN(200)-100))
				case 1:
					value = -math.Pow(gamma, float64(rng.IntN(200)-100))
				case 2:
					value = minIndexableValue
				case 3:
					value = -minIndexableValue
				default:
					value = math.MaxFloat64 * (0.5 + 0.5*rng.Float64())
				}
			}
			sk.Add(value)
		}

		dist, err := sk.Distribution()
		require.NoError(t, err, "trial %d failed", trial)
		assertDistributionInvariants(t, sk, dist)
	}
}

func TestDDSketchDistributionInvalidInternalStateFailsClosed(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		sketch *DDSketch
	}{
		{
			name: "count mismatch with bins",
			sketch: &DDSketch{
				posBins: map[int32]int64{0: 3},
				count:   5,
				minVal:  1.0,
				maxVal:  1.0,
			},
		},
		{
			name: "zero count with populated bins",
			sketch: &DDSketch{
				posBins: map[int32]int64{0: 1},
				count:   0,
			},
		},
		{
			name: "negative total count",
			sketch: &DDSketch{
				count: -1,
			},
		},
		{
			name: "NaN min bound",
			sketch: &DDSketch{
				posBins: map[int32]int64{0: 1},
				count:   1,
				minVal:  math.NaN(),
				maxVal:  1.0,
			},
		},
		{
			name: "Inf max bound",
			sketch: &DDSketch{
				posBins: map[int32]int64{0: 1},
				count:   1,
				minVal:  1.0,
				maxVal:  math.Inf(1),
			},
		},
		{
			name: "inverted min max bounds",
			sketch: &DDSketch{
				posBins: map[int32]int64{0: 2},
				count:   2,
				minVal:  10.0,
				maxVal:  1.0,
			},
		},
		{
			name: "non-positive bin count",
			sketch: &DDSketch{
				posBins: map[int32]int64{0: 0},
				count:   1,
				minVal:  1.0,
				maxVal:  1.0,
			},
		},
		{
			name: "positive bin key outside observed max",
			sketch: &DDSketch{
				posBins: map[int32]int64{500: 1},
				count:   1,
				minVal:  1.0,
				maxVal:  1.0,
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := tc.sketch.Distribution()
			require.ErrorIs(t, err, ErrInvalidSketch)
		})
	}
}

func TestDDSketchUnmarshalBinaryRejectsCorruptBoundsAndKeys(t *testing.T) {
	t.Parallel()

	encodeRawFull := func(minVal, maxVal float64, zeroCount uint64, posBins map[int32]uint64, negBins map[int32]uint64) []byte {
		buf := []byte{binaryVersion, flagHasValues}
		var floatBuf [8]byte
		binary.LittleEndian.PutUint64(floatBuf[:], math.Float64bits(minVal))
		buf = append(buf, floatBuf[:]...)
		binary.LittleEndian.PutUint64(floatBuf[:], math.Float64bits(maxVal))
		buf = append(buf, floatBuf[:]...)
		buf = binary.AppendUvarint(buf, zeroCount)
		appendMap := func(m map[int32]uint64) {
			buf = binary.AppendUvarint(buf, uint64(len(m)))
			if len(m) == 0 {
				return
			}
			keys := make([]int32, 0, len(m))
			for key := range m {
				keys = append(keys, key)
			}
			slices.Sort(keys)
			var prevKey int32
			for index, key := range keys {
				if index == 0 {
					buf = binary.AppendVarint(buf, int64(key))
				} else {
					buf = binary.AppendUvarint(buf, uint64(int64(key)-int64(prevKey)))
				}
				buf = binary.AppendUvarint(buf, m[key])
				prevKey = key
			}
		}
		appendMap(posBins)
		appendMap(negBins)
		return buf
	}

	cases := []struct {
		name string
		data []byte
	}{
		{name: "trailing bytes on empty sketch", data: []byte{binaryVersion, 0, 0x42}},
		{name: "NaN min bound", data: encodeRawFull(math.NaN(), 1.0, 0, map[int32]uint64{0: 1}, nil)},
		{name: "Inf max bound", data: encodeRawFull(1.0, math.Inf(1), 0, map[int32]uint64{0: 1}, nil)},
		{name: "min greater than max", data: encodeRawFull(10.0, 1.0, 0, map[int32]uint64{0: 1}, nil)},
		{name: "positive bin key beyond maxVal", data: encodeRawFull(1.0, 1.0, 0, map[int32]uint64{500: 1}, nil)},
		{name: "positive bin key below minBinIndex", data: encodeRawFull(1.0, 1.0, 0, map[int32]uint64{minBinIndex - 1: 1}, nil)},
		{name: "zero bin outside positive bounds", data: encodeRawFull(1.0, 2.0, 1, map[int32]uint64{valueIndex(2.0): 1}, nil)},
		{name: "total count overflow", data: encodeRawFull(0.0, 1.0, math.MaxInt64, map[int32]uint64{0: 1}, nil)},
		{name: "positive max bound missing corresponding bin", data: encodeRawFull(1.0, 1.0, 0, map[int32]uint64{valueIndex(0.5): 1}, nil)},
		{name: "positive range missing max bin", data: encodeRawFull(1.0, 10.0, 0, map[int32]uint64{valueIndex(1.0): 1}, nil)},
		{name: "negative min bound missing corresponding bin", data: encodeRawFull(-1.0, -1.0, 0, nil, map[int32]uint64{valueIndex(0.5): 1})},
		{name: "observed min in zero bucket without zero count", data: encodeRawFull(0.0, 10.0, 0, map[int32]uint64{valueIndex(10.0): 1}, nil)},
		{name: "observed max in zero bucket without zero count", data: encodeRawFull(-10.0, 0.0, 0, nil, map[int32]uint64{valueIndex(10.0): 1})},
		{name: "mixed sign bounds missing negative min bin", data: encodeRawFull(-10.0, 10.0, 0, map[int32]uint64{valueIndex(10.0): 1}, nil)},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			sk := New()
			require.ErrorIs(t, sk.UnmarshalBinary(tc.data), ErrInvalidBinary)
		})
	}
}
