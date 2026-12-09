// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package sketch

import (
	"math/rand/v2"
	"testing"

	"github.com/stretchr/testify/require"
)

// encodedSketchFixtures returns encoded sketches of deliberately varied shape:
// positive-only, negative-only, mixed, sub-indexable (zero bucket) and empty.
func encodedSketchFixtures(t *testing.T) [][]byte {
	t.Helper()
	random := rand.New(rand.NewPCG(7, 11))

	shapes := [][]float64{
		{1, 2, 3, 5, 8, 13, 21},
		{-1, -4, -9, -16},
		{-5, 0, 5, 1e-12, -1e-12, 250.5},
		{1e-12, 1e-12, 1e-12},
		{},
	}
	wide := make([]float64, 0, 400)
	for range 400 {
		wide = append(wide, random.Float64()*1000-500)
	}
	shapes = append(shapes, wide)

	encoded := make([][]byte, 0, len(shapes))
	for _, values := range shapes {
		sk := New()
		for _, value := range values {
			sk.Add(value)
		}
		data, err := sk.MarshalBinary()
		require.NoError(t, err)
		encoded = append(encoded, data)
	}
	return encoded
}

// requireSketchesEquivalent compares two sketches through their whole public
// surface, since their unexported bin maps may differ in capacity.
func requireSketchesEquivalent(t *testing.T, want, got *DDSketch) {
	t.Helper()
	require.Equal(t, want.Count(), got.Count())
	for _, quantile := range []float64{0, 0.1, 0.5, 0.9, 0.95, 0.99, 1} {
		require.InDelta(t, want.Quantile(quantile), got.Quantile(quantile), 1e-9,
			"quantile %v", quantile)
	}
	wantDist, wantErr := want.Distribution()
	gotDist, gotErr := got.Distribution()
	require.Equal(t, wantErr == nil, gotErr == nil)
	if wantErr == nil {
		require.Equal(t, wantDist, gotDist)
	}
	wantBytes, err := want.MarshalBinary()
	require.NoError(t, err)
	gotBytes, err := got.MarshalBinary()
	require.NoError(t, err)
	require.Equal(t, wantBytes, gotBytes)
}

func TestUnmarshalBinaryThroughReusedSketchMatchesFreshSketch(t *testing.T) {
	fixtures := encodedSketchFixtures(t)
	reused := New()

	// Decoding the fixtures in sequence through one value, twice over, must
	// agree with a fresh value every time: no payload may leak into the next.
	for round := range 2 {
		for index, data := range fixtures {
			fresh := New()
			require.NoError(t, fresh.UnmarshalBinary(data))
			require.NoError(t, reused.UnmarshalBinary(data))
			requireSketchesEquivalent(t, fresh, reused)
			require.Equalf(t, fresh.posBins, reused.posBins, "round %d fixture %d positive bins", round, index)
			require.Equalf(t, fresh.negBins, reused.negBins, "round %d fixture %d negative bins", round, index)
		}
	}
}

func TestUnmarshalBinaryLeavesSketchEmptyOnMalformedPayload(t *testing.T) {
	corrupt := [][]byte{
		nil,
		{99, 0},
		{1, 9},
		{1, 1, 0, 0},
		{1, 0, 7},
	}

	for _, data := range corrupt {
		sk := New()
		sk.Add(5)
		sk.Add(-5)
		require.ErrorIs(t, sk.UnmarshalBinary(data), ErrInvalidBinary)
		require.Zero(t, sk.Count(), "a rejected payload must not leave samples behind")
		require.Empty(t, sk.posBins)
		require.Empty(t, sk.negBins)

		// The emptied sketch is still usable.
		sk.Add(1)
		require.Equal(t, int64(1), sk.Count())
	}
}

func TestResetKeepsSketchUsableAndEmpty(t *testing.T) {
	sk := New()
	for _, value := range []float64{1, -2, 0, 1e-12, 400} {
		sk.Add(value)
	}
	require.Positive(t, sk.Count())

	sk.Reset()
	require.Zero(t, sk.Count())
	require.Empty(t, sk.posBins)
	require.Empty(t, sk.negBins)

	encoded, err := sk.MarshalBinary()
	require.NoError(t, err)
	fresh := New()
	freshEncoded, err := fresh.MarshalBinary()
	require.NoError(t, err)
	require.Equal(t, freshEncoded, encoded)

	sk.Add(3)
	require.Equal(t, int64(1), sk.Count())
	require.InDelta(t, 3.0, sk.Quantile(0.5), 3.0*RelativeAccuracy)
}

// TestUnmarshalBinaryIntoReusedSketchDoesNotAllocate pins the property the
// metric scan loops depend on: once a reused sketch's bin maps are large
// enough, decoding another stored sketch through it allocates nothing.
func TestUnmarshalBinaryIntoReusedSketchDoesNotAllocate(t *testing.T) {
	source := New()
	for index := range 200 {
		source.Add(float64(index) + 0.5)
	}
	data, err := source.MarshalBinary()
	require.NoError(t, err)

	reused := New()
	require.NoError(t, reused.UnmarshalBinary(data))

	allocs := testing.AllocsPerRun(200, func() {
		if err := reused.UnmarshalBinary(data); err != nil {
			t.Fatal(err)
		}
	})
	require.Zero(t, allocs, "decoding through a warmed sketch must not allocate")
}

func BenchmarkUnmarshalBinary(b *testing.B) {
	source := New()
	for index := range 200 {
		source.Add(float64(index) + 0.5)
	}
	data, err := source.MarshalBinary()
	if err != nil {
		b.Fatal(err)
	}

	b.Run("fresh sketch per payload", func(b *testing.B) {
		b.ReportAllocs()
		for range b.N {
			if err := New().UnmarshalBinary(data); err != nil {
				b.Fatal(err)
			}
		}
	})

	b.Run("reused sketch", func(b *testing.B) {
		reused := New()
		b.ReportAllocs()
		for range b.N {
			if err := reused.UnmarshalBinary(data); err != nil {
				b.Fatal(err)
			}
		}
	})
}
