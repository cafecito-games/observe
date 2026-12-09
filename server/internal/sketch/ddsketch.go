// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package sketch

import (
	"encoding/binary"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
)

const (
	// RelativeAccuracy is the target relative error bound for DDSketch quantiles.
	RelativeAccuracy = 0.01

	// MaxBins caps the total number of sparse logarithmic bins stored per sketch.
	MaxBins = 512

	minIndexableValue = 1e-9
	binaryVersion     = 1
	flagHasValues     = 1 << 0
)

var (
	gamma      = (1.0 + RelativeAccuracy) / (1.0 - RelativeAccuracy)
	multiplier = 1.0 / math.Log(gamma)

	// ErrInvalidBinary indicates malformed or unsupported binary sketch bytes.
	ErrInvalidBinary = errors.New("invalid ddsketch binary payload")
)

// DDSketch is a mergeable quantile sketch with bounded relative accuracy.
type DDSketch struct {
	posBins   map[int32]int64
	negBins   map[int32]int64
	zeroCount int64
	count     int64
	minVal    float64
	maxVal    float64
}

// New creates an empty DDSketch with 1% relative accuracy and a 512-bin cap.
func New() *DDSketch {
	return &DDSketch{}
}

// Reset empties the sketch while keeping its bin maps, so one value can decode
// many stored sketches in a scan and pay for its maps once.
func (s *DDSketch) Reset() {
	if s == nil {
		return
	}
	clear(s.posBins)
	clear(s.negBins)
	s.zeroCount = 0
	s.count = 0
	s.minVal = 0
	s.maxVal = 0
}

// Clone returns a deep copy of the sketch.
func (s *DDSketch) Clone() *DDSketch {
	if s == nil {
		return New()
	}
	clone := &DDSketch{
		zeroCount: s.zeroCount,
		count:     s.count,
		minVal:    s.minVal,
		maxVal:    s.maxVal,
	}
	if len(s.posBins) > 0 {
		clone.posBins = maps.Clone(s.posBins)
	}
	if len(s.negBins) > 0 {
		clone.negBins = maps.Clone(s.negBins)
	}
	return clone
}

// Add inserts a single sample value into the sketch. NaN and Inf values are ignored.
func (s *DDSketch) Add(value float64) {
	if s == nil || math.IsNaN(value) || math.IsInf(value, 0) {
		return
	}
	if s.count == 0 {
		s.minVal = value
		s.maxVal = value
	} else {
		if value < s.minVal {
			s.minVal = value
		}
		if value > s.maxVal {
			s.maxVal = value
		}
	}
	s.count++

	switch {
	case value >= minIndexableValue:
		if s.posBins == nil {
			s.posBins = make(map[int32]int64, 16)
		}
		s.posBins[valueIndex(value)]++
	case value <= -minIndexableValue:
		if s.negBins == nil {
			s.negBins = make(map[int32]int64, 16)
		}
		s.negBins[valueIndex(-value)]++
	default:
		s.zeroCount++
	}

	s.enforceBinLimit()
}

// Merge folds all samples from other into s.
func (s *DDSketch) Merge(other *DDSketch) {
	if s == nil || other == nil || other.count == 0 {
		return
	}
	if s.count == 0 {
		s.minVal = other.minVal
		s.maxVal = other.maxVal
	} else {
		if other.minVal < s.minVal {
			s.minVal = other.minVal
		}
		if other.maxVal > s.maxVal {
			s.maxVal = other.maxVal
		}
	}
	s.count += other.count
	s.zeroCount += other.zeroCount

	if len(other.posBins) > 0 {
		if s.posBins == nil {
			s.posBins = make(map[int32]int64, len(other.posBins))
		}
		for key, count := range other.posBins {
			s.posBins[key] += count
		}
	}
	if len(other.negBins) > 0 {
		if s.negBins == nil {
			s.negBins = make(map[int32]int64, len(other.negBins))
		}
		for key, count := range other.negBins {
			s.negBins[key] += count
		}
	}

	s.enforceBinLimit()
}

// Count returns the total number of samples inserted into the sketch.
func (s *DDSketch) Count() int64 {
	if s == nil {
		return 0
	}
	return s.count
}

// Quantile estimates the value at quantile q in [0, 1]. Returns 0 for an empty sketch.
func (s *DDSketch) Quantile(q float64) float64 {
	if s == nil || s.count == 0 {
		return 0
	}
	if math.IsNaN(q) {
		return 0
	}
	if q <= 0 {
		return s.minVal
	}
	if q >= 1 {
		return s.maxVal
	}
	if s.count == 1 {
		return s.minVal
	}

	target := q * float64(s.count)
	var seen int64

	if len(s.negBins) > 0 {
		negKeys := sortedKeys(s.negBins)
		// Larger negative magnitude index corresponds to smaller (more negative) values.
		for index := len(negKeys) - 1; index >= 0; index-- {
			key := negKeys[index]
			seen += s.negBins[key]
			if float64(seen) >= target {
				return clamp(-binValue(key), s.minVal, s.maxVal)
			}
		}
	}

	if s.zeroCount > 0 {
		seen += s.zeroCount
		if float64(seen) >= target {
			return clamp(0, s.minVal, s.maxVal)
		}
	}

	if len(s.posBins) > 0 {
		posKeys := sortedKeys(s.posBins)
		for _, key := range posKeys {
			seen += s.posBins[key]
			if float64(seen) >= target {
				return clamp(binValue(key), s.minVal, s.maxVal)
			}
		}
	}

	return s.maxVal
}

// MarshalBinary encodes the sketch into a compact varint-based binary representation.
func (s *DDSketch) MarshalBinary() ([]byte, error) {
	if s == nil || s.count == 0 {
		return []byte{binaryVersion, 0}, nil
	}

	buf := make([]byte, 0, 24+(len(s.posBins)+len(s.negBins))*4)
	buf = append(buf, binaryVersion, flagHasValues)

	var floatBuf [8]byte
	binary.LittleEndian.PutUint64(floatBuf[:], math.Float64bits(s.minVal))
	buf = append(buf, floatBuf[:]...)
	binary.LittleEndian.PutUint64(floatBuf[:], math.Float64bits(s.maxVal))
	buf = append(buf, floatBuf[:]...)

	buf = binary.AppendUvarint(buf, uint64(s.zeroCount))
	buf = encodeBins(buf, s.posBins)
	buf = encodeBins(buf, s.negBins)
	return buf, nil
}

// UnmarshalBinary decodes a sketch previously encoded by MarshalBinary. It
// refills the receiver's existing bin maps rather than allocating new ones, so
// decoding a sequence of stored sketches through one value allocates once. A
// malformed payload leaves the receiver empty rather than carrying over what it
// held before.
func (s *DDSketch) UnmarshalBinary(data []byte) error {
	if s == nil {
		return ErrInvalidBinary
	}
	if err := s.unmarshalBinary(data); err != nil {
		s.Reset()
		return err
	}
	return nil
}

func (s *DDSketch) unmarshalBinary(data []byte) error {
	if len(data) < 2 {
		return fmt.Errorf("%w: truncated header", ErrInvalidBinary)
	}
	if data[0] != binaryVersion {
		return fmt.Errorf("%w: unsupported version %d", ErrInvalidBinary, data[0])
	}

	flags := data[1]
	if flags == 0 {
		if len(data) != 2 {
			return fmt.Errorf("%w: trailing bytes on empty sketch (%d)", ErrInvalidBinary, len(data)-2)
		}
		s.Reset()
		return nil
	}
	if flags != flagHasValues {
		return fmt.Errorf("%w: unsupported flags %d", ErrInvalidBinary, flags)
	}

	offset := 2
	if len(data)-offset < 16 {
		return fmt.Errorf("%w: truncated bounds", ErrInvalidBinary)
	}
	minVal := math.Float64frombits(binary.LittleEndian.Uint64(data[offset : offset+8]))
	maxVal := math.Float64frombits(binary.LittleEndian.Uint64(data[offset+8 : offset+16]))
	if math.IsNaN(minVal) || math.IsInf(minVal, 0) || math.IsNaN(maxVal) || math.IsInf(maxVal, 0) || minVal > maxVal {
		return fmt.Errorf("%w: invalid bounds [%v, %v]", ErrInvalidBinary, minVal, maxVal)
	}
	offset += 16

	zeroCountU64, n := binary.Uvarint(data[offset:])
	if n <= 0 || zeroCountU64 > math.MaxInt64 {
		return fmt.Errorf("%w: invalid zero count", ErrInvalidBinary)
	}
	offset += n

	// The receiver's maps are reused as the decode destination. Every failure
	// below leaves them partly filled, which UnmarshalBinary resolves by
	// resetting the sketch before it returns the error.
	posBins, posTotal, nextOffset, err := decodeBinsInto(s.posBins, data, offset)
	if err != nil {
		return err
	}
	offset = nextOffset

	negBins, negTotal, nextOffset, err := decodeBinsInto(s.negBins, data, offset)
	if err != nil {
		return err
	}
	offset = nextOffset

	if offset != len(data) {
		return fmt.Errorf("%w: trailing bytes (%d)", ErrInvalidBinary, len(data)-offset)
	}
	if len(posBins)+len(negBins) > MaxBins {
		return fmt.Errorf("%w: bin count %d exceeds max %d", ErrInvalidBinary, len(posBins)+len(negBins), MaxBins)
	}

	zeroCount := int64(zeroCountU64)
	if posTotal > math.MaxInt64-zeroCount {
		return fmt.Errorf("%w: total count overflow", ErrInvalidBinary)
	}
	totalCount := zeroCount + posTotal
	if negTotal > math.MaxInt64-totalCount {
		return fmt.Errorf("%w: total count overflow", ErrInvalidBinary)
	}
	totalCount += negTotal
	if totalCount <= 0 {
		return fmt.Errorf("%w: non-empty flags with zero total count", ErrInvalidBinary)
	}

	if err := validateBinKeys(minVal, maxVal, zeroCount, posBins, negBins); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidBinary, err)
	}

	s.posBins = posBins
	s.negBins = negBins
	s.zeroCount = zeroCount
	s.count = totalCount
	s.minVal = minVal
	s.maxVal = maxVal
	return nil
}

func valueIndex(positiveValue float64) int32 {
	return int32(math.Ceil(math.Log(positiveValue) * multiplier))
}

func binValue(index int32) float64 {
	return 2.0 * math.Pow(gamma, float64(index)) / (gamma + 1.0)
}

func clamp(value, low, high float64) float64 {
	if value < low {
		return low
	}
	if value > high {
		return high
	}
	return value
}

func (s *DDSketch) enforceBinLimit() {
	if len(s.posBins)+len(s.negBins) <= MaxBins {
		return
	}
	if len(s.negBins) == 0 {
		collapseLowest(s.posBins, MaxBins)
		return
	}
	if len(s.posBins) == 0 {
		collapseLowest(s.negBins, MaxBins)
		return
	}
	half := MaxBins / 2
	collapseLowest(s.posBins, half)
	collapseLowest(s.negBins, half)
}

// collapseLowest collapses all bins below maxKey-(limit-1) into that floor bin.
// This floor-based rule is associative and commutative under Merge.
func collapseLowest(bins map[int32]int64, limit int) {
	if len(bins) <= limit || limit <= 0 {
		return
	}
	var maxKey int32
	first := true
	for key := range bins {
		if first || key > maxKey {
			maxKey = key
			first = false
		}
	}
	floorKey := maxKey - int32(limit-1)
	var collapsed int64
	for key, count := range bins {
		if key < floorKey {
			collapsed += count
			delete(bins, key)
		}
	}
	if collapsed > 0 {
		bins[floorKey] += collapsed
	}
}

func sortedKeys(bins map[int32]int64) []int32 {
	keys := make([]int32, 0, len(bins))
	for key := range bins {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	return keys
}

func encodeBins(buf []byte, bins map[int32]int64) []byte {
	buf = binary.AppendUvarint(buf, uint64(len(bins)))
	if len(bins) == 0 {
		return buf
	}
	keys := sortedKeys(bins)
	var prevKey int32
	for index, key := range keys {
		if index == 0 {
			buf = binary.AppendVarint(buf, int64(key))
		} else {
			delta := int64(key) - int64(prevKey)
			buf = binary.AppendUvarint(buf, uint64(delta))
		}
		buf = binary.AppendUvarint(buf, uint64(bins[key]))
		prevKey = key
	}
	return buf
}

// decodeBinsInto decodes one bin table, refilling dst when the caller supplies
// a map to reuse and allocating one otherwise. dst is cleared first, so a
// sketch decoded through a reused value never inherits a previous payload's
// bins. An empty bin table yields a nil map, exactly as a freshly built sketch
// with no bins carries.
func decodeBinsInto(dst map[int32]int64, data []byte, offset int) (map[int32]int64, int64, int, error) {
	clear(dst)

	binCountU64, n := binary.Uvarint(data[offset:])
	if n <= 0 {
		return nil, 0, 0, fmt.Errorf("%w: invalid bin count", ErrInvalidBinary)
	}
	offset += n
	if binCountU64 > MaxBins {
		return nil, 0, 0, fmt.Errorf("%w: bin count %d exceeds max %d", ErrInvalidBinary, binCountU64, MaxBins)
	}
	if binCountU64 == 0 {
		return nil, 0, offset, nil
	}

	bins := dst
	if bins == nil {
		bins = make(map[int32]int64, binCountU64)
	}
	var total int64
	var prevKey int64
	for index := range int(binCountU64) {
		var key int64
		if index == 0 {
			firstKey, readLen := binary.Varint(data[offset:])
			if readLen <= 0 || firstKey < math.MinInt32 || firstKey > math.MaxInt32 {
				return nil, 0, 0, fmt.Errorf("%w: invalid first bin key", ErrInvalidBinary)
			}
			offset += readLen
			key = firstKey
		} else {
			delta, readLen := binary.Uvarint(data[offset:])
			if readLen <= 0 || delta == 0 {
				return nil, 0, 0, fmt.Errorf("%w: invalid bin key delta", ErrInvalidBinary)
			}
			offset += readLen
			key = prevKey + int64(delta)
			if key < math.MinInt32 || key > math.MaxInt32 {
				return nil, 0, 0, fmt.Errorf("%w: bin key out of range", ErrInvalidBinary)
			}
		}
		countU64, readLen := binary.Uvarint(data[offset:])
		if readLen <= 0 || countU64 == 0 || countU64 > math.MaxInt64 {
			return nil, 0, 0, fmt.Errorf("%w: invalid bin count value", ErrInvalidBinary)
		}
		offset += readLen

		count := int64(countU64)
		if count > math.MaxInt64-total {
			return nil, 0, 0, fmt.Errorf("%w: bin count overflow", ErrInvalidBinary)
		}
		bins[int32(key)] = count
		total += count
		prevKey = key
	}

	return bins, total, offset, nil
}
