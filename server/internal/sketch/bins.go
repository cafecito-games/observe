// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package sketch

import (
	"errors"
	"fmt"
	"math"
)

var (
	// ErrInvalidSketch indicates an internal consistency failure in a DDSketch.
	ErrInvalidSketch = errors.New("invalid ddsketch state")

	minBinIndex = valueIndex(minIndexableValue)
)

// Bin represents one adaptive numeric interval [Lower, Upper] and the number of
// samples that fell into it.
type Bin struct {
	Lower float64
	Upper float64
	Count int64
}

// Distribution is a read-only projection of a DDSketch into ascending,
// non-overlapping adaptive bins bounded by the exact observed min and max.
type Distribution struct {
	Count            int64
	Min              float64
	Max              float64
	RelativeAccuracy float64
	Bins             []Bin
}

// Distribution projects the sketch into ascending, non-overlapping numeric bins
// bounded by observed min and max without mutating the sketch.
func (s *DDSketch) Distribution() (Distribution, error) {
	if s == nil {
		return Distribution{
			RelativeAccuracy: RelativeAccuracy,
			Bins:             []Bin{},
		}, nil
	}
	if s.count < 0 || s.zeroCount < 0 {
		return Distribution{}, fmt.Errorf("%w: negative sample count", ErrInvalidSketch)
	}
	if s.count == 0 {
		if s.zeroCount != 0 || len(s.posBins) > 0 || len(s.negBins) > 0 {
			return Distribution{}, fmt.Errorf("%w: zero total count with populated bins", ErrInvalidSketch)
		}
		return Distribution{
			RelativeAccuracy: RelativeAccuracy,
			Bins:             []Bin{},
		}, nil
	}
	if math.IsNaN(s.minVal) || math.IsInf(s.minVal, 0) || math.IsNaN(s.maxVal) || math.IsInf(s.maxVal, 0) || s.minVal > s.maxVal {
		return Distribution{}, fmt.Errorf("%w: invalid observed bounds [%v, %v]", ErrInvalidSketch, s.minVal, s.maxVal)
	}
	if len(s.posBins)+len(s.negBins) > MaxBins {
		return Distribution{}, fmt.Errorf("%w: bin count %d exceeds max %d", ErrInvalidSketch, len(s.posBins)+len(s.negBins), MaxBins)
	}
	if err := validateBinKeys(s.minVal, s.maxVal, s.zeroCount, s.posBins, s.negBins); err != nil {
		return Distribution{}, fmt.Errorf("%w: %v", ErrInvalidSketch, err)
	}

	capacity := len(s.negBins) + len(s.posBins)
	if s.zeroCount > 0 {
		capacity++
	}
	bins := make([]Bin, 0, capacity)
	var projectedCount int64

	if len(s.negBins) > 0 {
		negKeys := sortedKeys(s.negBins)
		for index := len(negKeys) - 1; index >= 0; index-- {
			key := negKeys[index]
			binCount := s.negBins[key]
			if binCount <= 0 {
				return Distribution{}, fmt.Errorf("%w: non-positive negative bin count %d", ErrInvalidSketch, binCount)
			}
			if binCount > math.MaxInt64-projectedCount {
				return Distribution{}, fmt.Errorf("%w: bin count overflow", ErrInvalidSketch)
			}
			projectedCount += binCount
			bins = append(bins, Bin{
				Lower: clamp(-binUpperMagnitude(key), s.minVal, s.maxVal),
				Upper: clamp(-binLowerMagnitude(key), s.minVal, s.maxVal),
				Count: binCount,
			})
		}
	}

	if s.zeroCount > 0 {
		if s.zeroCount > math.MaxInt64-projectedCount {
			return Distribution{}, fmt.Errorf("%w: bin count overflow", ErrInvalidSketch)
		}
		projectedCount += s.zeroCount
		bins = append(bins, Bin{
			Lower: clamp(-minIndexableValue, s.minVal, s.maxVal),
			Upper: clamp(minIndexableValue, s.minVal, s.maxVal),
			Count: s.zeroCount,
		})
	}

	if len(s.posBins) > 0 {
		posKeys := sortedKeys(s.posBins)
		for _, key := range posKeys {
			binCount := s.posBins[key]
			if binCount <= 0 {
				return Distribution{}, fmt.Errorf("%w: non-positive positive bin count %d", ErrInvalidSketch, binCount)
			}
			if binCount > math.MaxInt64-projectedCount {
				return Distribution{}, fmt.Errorf("%w: bin count overflow", ErrInvalidSketch)
			}
			projectedCount += binCount
			bins = append(bins, Bin{
				Lower: clamp(binLowerMagnitude(key), s.minVal, s.maxVal),
				Upper: clamp(binUpperMagnitude(key), s.minVal, s.maxVal),
				Count: binCount,
			})
		}
	}

	if len(bins) == 0 {
		return Distribution{}, fmt.Errorf("%w: non-empty count %d with no bins", ErrInvalidSketch, s.count)
	}
	if projectedCount != s.count {
		return Distribution{}, fmt.Errorf("%w: projected bin count %d does not match sketch count %d", ErrInvalidSketch, projectedCount, s.count)
	}

	// Pin outermost bounds to exact observed min and max so uncollapsed tails
	// tighten to observed extrema and collapsed floor bins span their full
	// collapsed observed range.
	bins[0].Lower = s.minVal
	bins[len(bins)-1].Upper = s.maxVal

	for index, bin := range bins {
		if math.IsNaN(bin.Lower) || math.IsInf(bin.Lower, 0) || math.IsNaN(bin.Upper) || math.IsInf(bin.Upper, 0) {
			return Distribution{}, fmt.Errorf("%w: non-finite bin bounds at index %d", ErrInvalidSketch, index)
		}
		if bin.Lower > bin.Upper {
			return Distribution{}, fmt.Errorf("%w: inverted bin bounds [%v, %v] at index %d", ErrInvalidSketch, bin.Lower, bin.Upper, index)
		}
		if bin.Lower < s.minVal || bin.Upper > s.maxVal {
			return Distribution{}, fmt.Errorf("%w: bin bounds [%v, %v] exceed observed [%v, %v]", ErrInvalidSketch, bin.Lower, bin.Upper, s.minVal, s.maxVal)
		}
		if index > 0 && bins[index-1].Upper > bin.Lower {
			return Distribution{}, fmt.Errorf("%w: overlapping bins at index %d (%v > %v)", ErrInvalidSketch, index, bins[index-1].Upper, bin.Lower)
		}
	}

	return Distribution{
		Count:            s.count,
		Min:              s.minVal,
		Max:              s.maxVal,
		RelativeAccuracy: RelativeAccuracy,
		Bins:             bins,
	}, nil
}

func binLowerMagnitude(index int32) float64 {
	return max(math.Pow(gamma, float64(index-1)), minIndexableValue)
}

func binUpperMagnitude(index int32) float64 {
	return max(math.Pow(gamma, float64(index)), minIndexableValue)
}

func validateBinKeys(minVal, maxVal float64, zeroCount int64, posBins, negBins map[int32]int64) error {
	if zeroCount > 0 && (minVal >= minIndexableValue || maxVal <= -minIndexableValue) {
		return fmt.Errorf("zero bin outside observed bounds [%v, %v]", minVal, maxVal)
	}
	if len(posBins) > 0 {
		if maxVal < minIndexableValue {
			return fmt.Errorf("positive bins with max %v", maxVal)
		}
		maxPosKey := valueIndex(maxVal)
		for key := range posBins {
			if key < minBinIndex || key > maxPosKey {
				return fmt.Errorf("positive bin key %d outside [%d, %d]", key, minBinIndex, maxPosKey)
			}
		}
	}
	if len(negBins) > 0 {
		if minVal > -minIndexableValue {
			return fmt.Errorf("negative bins with min %v", minVal)
		}
		maxNegKey := valueIndex(-minVal)
		for key := range negBins {
			if key < minBinIndex || key > maxNegKey {
				return fmt.Errorf("negative bin key %d outside [%d, %d]", key, minBinIndex, maxNegKey)
			}
		}
	}
	return nil
}
