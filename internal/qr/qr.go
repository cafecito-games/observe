// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package qr

import (
	"fmt"
)

var (
	gfExp [512]byte
	gfLog [256]byte
)

func init() {
	value := 1
	for i := range 255 {
		gfExp[i] = byte(value)
		gfLog[value] = byte(i)
		value <<= 1
		if value >= 256 {
			value ^= gfPrimitivePolynomial
		}
	}
	for i := 255; i < len(gfExp); i++ {
		gfExp[i] = gfExp[i-255]
	}
}

// Code represents an encoded ISO/IEC 18004 QR code matrix.
type Code struct {
	Version int
	Level   Level
	Size    int
	Mask    int
	modules []bool
}

// At reports whether the module at (row, column) is dark.
// Coordinates outside [0, Size) return false.
func (c *Code) At(row, column int) bool {
	if c == nil || row < 0 || column < 0 || row >= c.Size || column >= c.Size {
		return false
	}
	return c.modules[row*c.Size+column]
}

// EncodeString encodes text in Byte mode at the requested error correction level.
func EncodeString(text string, level Level) (*Code, error) {
	return Encode([]byte(text), level)
}

// Encode encodes raw bytes in ISO/IEC 18004 Byte mode using the smallest version
// that fits data at the requested error correction level.
func Encode(data []byte, level Level) (*Code, error) {
	if !level.valid() {
		return nil, fmt.Errorf("qr: unsupported error correction level %d", level)
	}

	version, err := selectVersion(len(data), level)
	if err != nil {
		return nil, err
	}

	dataCodewords := encodeByteData(data, version, level)
	bitStream := interleaveAndEncodeEC(dataCodewords, version, level)

	size := matrixSize(version)
	baseModules := make([]bool, size*size)
	functionMask := make([]bool, size*size)

	drawFunctionPatterns(baseModules, functionMask, size, version)
	placeDataBits(baseModules, functionMask, size, bitStream)

	bestMask := 0
	bestScore := -1
	var bestModules []bool

	candidate := make([]bool, size*size)
	for mask := range 8 {
		copy(candidate, baseModules)
		applyMask(candidate, functionMask, size, mask)
		drawFormatBits(candidate, size, level, mask)
		score := penaltyScore(candidate, size)
		if bestScore < 0 || score < bestScore {
			bestScore = score
			bestMask = mask
			bestModules = append(bestModules[:0], candidate...)
		}
	}

	return &Code{
		Version: version,
		Level:   level,
		Size:    size,
		Mask:    bestMask,
		modules: bestModules,
	}, nil
}

func selectVersion(payloadBytes int, level Level) (int, error) {
	for version := minVersion; version <= maxVersion; version++ {
		capacityBits := dataCodewordCount(version, level) * 8
		requiredBits := 4 + byteCharacterCountBits(version) + payloadBytes*8
		if requiredBits <= capacityBits {
			return version, nil
		}
	}
	maxBits := dataCodewordCount(maxVersion, level)*8 - 4 - byteCharacterCountBits(maxVersion)
	return 0, fmt.Errorf("qr: payload of %d bytes exceeds maximum capacity of %d bytes for level %s", payloadBytes, maxBits/8, level)
}

func encodeByteData(data []byte, version int, level Level) []byte {
	capacityBytes := dataCodewordCount(version, level)
	bitBuffer := make([]bool, 0, capacityBytes*8)

	appendBits := func(value, bitCount int) {
		for shift := bitCount - 1; shift >= 0; shift-- {
			bitBuffer = append(bitBuffer, (value>>shift)&1 == 1)
		}
	}

	appendBits(byteModeIndicator, 4)
	appendBits(len(data), byteCharacterCountBits(version))
	for _, b := range data {
		appendBits(int(b), 8)
	}

	capacityBits := capacityBytes * 8
	terminatorBits := min(4, capacityBits-len(bitBuffer))
	appendBits(0, terminatorBits)

	for len(bitBuffer)%8 != 0 {
		bitBuffer = append(bitBuffer, false)
	}

	codewords := make([]byte, 0, capacityBytes)
	for offset := 0; offset < len(bitBuffer); offset += 8 {
		var value byte
		for bit := range 8 {
			if bitBuffer[offset+bit] {
				value |= 1 << (7 - bit)
			}
		}
		codewords = append(codewords, value)
	}

	padBytes := [2]byte{0xEC, 0x11}
	for padIndex := 0; len(codewords) < capacityBytes; padIndex++ {
		codewords = append(codewords, padBytes[padIndex%2])
	}
	return codewords
}

func interleaveAndEncodeEC(dataCodewords []byte, version int, level Level) []bool {
	spec := ecSpecsByLevel[level][version]
	blockCount := spec.blockCount
	ecCount := spec.errorCorrectionCodewords

	shortCount := blockCount - len(dataCodewords)%blockCount
	shortDataLen := len(dataCodewords) / blockCount
	maxDataLen := shortDataLen
	if shortCount < blockCount {
		maxDataLen++
	}

	generator := rsGeneratorPolynomial(ecCount)
	dataBlocks := make([][]byte, blockCount)
	ecBlocks := make([][]byte, blockCount)

	offset := 0
	for blockIndex := range blockCount {
		blockLen := shortDataLen
		if blockIndex >= shortCount {
			blockLen++
		}
		block := dataCodewords[offset : offset+blockLen]
		offset += blockLen
		dataBlocks[blockIndex] = block
		ecBlocks[blockIndex] = rsComputeRemainder(block, generator, ecCount)
	}

	totalCodewords := totalCodewordsByVersion[version]
	interleaved := make([]byte, 0, totalCodewords)

	for column := range maxDataLen {
		for blockIndex := range blockCount {
			if column < len(dataBlocks[blockIndex]) {
				interleaved = append(interleaved, dataBlocks[blockIndex][column])
			}
		}
	}
	for column := range ecCount {
		for blockIndex := range blockCount {
			interleaved = append(interleaved, ecBlocks[blockIndex][column])
		}
	}

	bits := make([]bool, 0, len(interleaved)*8+remainderBitsByVersion[version])
	for _, codeword := range interleaved {
		for shift := 7; shift >= 0; shift-- {
			bits = append(bits, (codeword>>shift)&1 == 1)
		}
	}
	for range remainderBitsByVersion[version] {
		bits = append(bits, false)
	}
	return bits
}

func gfMul(a, b byte) byte {
	if a == 0 || b == 0 {
		return 0
	}
	return gfExp[int(gfLog[a])+int(gfLog[b])]
}

func rsGeneratorPolynomial(ecCount int) []byte {
	polynomial := []byte{1}
	for degree := range ecCount {
		factor := gfExp[degree]
		next := make([]byte, len(polynomial)+1)
		for i, coeff := range polynomial {
			next[i] ^= coeff
			next[i+1] ^= gfMul(coeff, factor)
		}
		polynomial = next
	}
	return polynomial
}

func rsComputeRemainder(data, generator []byte, ecCount int) []byte {
	remainder := make([]byte, len(data)+ecCount)
	copy(remainder, data)
	for i := range len(data) {
		lead := remainder[i]
		if lead == 0 {
			continue
		}
		for j := 1; j < len(generator); j++ {
			remainder[i+j] ^= gfMul(generator[j], lead)
		}
	}
	return remainder[len(data):]
}

func drawFunctionPatterns(modules, functionMask []bool, size, version int) {
	setFunction := func(row, column int, dark bool) {
		if row < 0 || column < 0 || row >= size || column >= size {
			return
		}
		index := row*size + column
		modules[index] = dark
		functionMask[index] = true
	}

	// Timing patterns span between the top-left and opposing finder separators.
	for i := 8; i < size-8; i++ {
		dark := i%2 == 0
		setFunction(6, i, dark)
		setFunction(i, 6, dark)
	}

	// Three 7x7 finder patterns plus 1-module light separators.
	drawFinder := func(topRow, leftColumn int) {
		for deltaRow := -1; deltaRow <= 7; deltaRow++ {
			for deltaColumn := -1; deltaColumn <= 7; deltaColumn++ {
				row := topRow + deltaRow
				column := leftColumn + deltaColumn
				distance := max(absInt(deltaRow-3), absInt(deltaColumn-3))
				dark := distance != 2 && distance != 4
				setFunction(row, column, dark)
			}
		}
	}
	drawFinder(0, 0)
	drawFinder(0, size-7)
	drawFinder(size-7, 0)

	// Alignment patterns (skipped where overlapping the three finder corners).
	coords := alignmentCoordinatesByVersion[version]
	if len(coords) > 0 {
		lastCoord := coords[len(coords)-1]
		for _, centerRow := range coords {
			for _, centerColumn := range coords {
				if (centerRow == coords[0] && centerColumn == coords[0]) ||
					(centerRow == coords[0] && centerColumn == lastCoord) ||
					(centerRow == lastCoord && centerColumn == coords[0]) {
					continue
				}
				for deltaRow := -2; deltaRow <= 2; deltaRow++ {
					for deltaColumn := -2; deltaColumn <= 2; deltaColumn++ {
						distance := max(absInt(deltaRow), absInt(deltaColumn))
						setFunction(centerRow+deltaRow, centerColumn+deltaColumn, distance != 1)
					}
				}
			}
		}
	}

	// Reserve format info cells before placing data; populated per mask candidate later.
	for i := range 9 {
		if i != 6 {
			setFunction(8, i, false)
			setFunction(i, 8, false)
		}
	}
	for i := range 8 {
		setFunction(8, size-1-i, false)
	}
	for i := range 7 {
		setFunction(size-1-i, 8, false)
	}
	// Fixed dark module adjacent to bottom-left format strip.
	setFunction(size-8, 8, true)

	// Version information blocks for version >= 7.
	if version >= 7 {
		bits := encodeVersionBits(version)
		for i := range 18 {
			dark := (bits>>i)&1 == 1
			a := size - 11 + i%3
			b := i / 3
			setFunction(b, a, dark)
			setFunction(a, b, dark)
		}
	}
}

func placeDataBits(modules, functionMask []bool, size int, bits []bool) {
	bitIndex := 0
	upward := true
	for right := size - 1; right >= 1; right -= 2 {
		if right == 6 {
			right = 5
		}
		for step := range size {
			row := step
			if upward {
				row = size - 1 - step
			}
			for colOffset := range 2 {
				column := right - colOffset
				index := row*size + column
				if functionMask[index] {
					continue
				}
				if bitIndex < len(bits) {
					modules[index] = bits[bitIndex]
					bitIndex++
				}
			}
		}
		upward = !upward
	}
}

func applyMask(modules, functionMask []bool, size, mask int) {
	for row := range size {
		for column := range size {
			index := row*size + column
			if !functionMask[index] && maskPredicate(mask, row, column) {
				modules[index] = !modules[index]
			}
		}
	}
}

func maskPredicate(mask, row, column int) bool {
	switch mask {
	case 0:
		return (row+column)%2 == 0
	case 1:
		return row%2 == 0
	case 2:
		return column%3 == 0
	case 3:
		return (row+column)%3 == 0
	case 4:
		return (row/2+column/3)%2 == 0
	case 5:
		return (row*column)%2+(row*column)%3 == 0
	case 6:
		return ((row*column)%2+(row*column)%3)%2 == 0
	case 7:
		return ((row+column)%2+(row*column)%3)%2 == 0
	default:
		return false
	}
}

func encodeFormatBits(level Level, mask int) int {
	data := (level.formatBits() << 3) | mask
	remainder := data << 10
	for shift := 4; shift >= 0; shift-- {
		if remainder&(1<<(shift+10)) != 0 {
			remainder ^= formatGeneratorPolynomial << shift
		}
	}
	return ((data << 10) | remainder) ^ formatMaskPattern
}

func encodeVersionBits(version int) int {
	remainder := version << 12
	for shift := 5; shift >= 0; shift-- {
		if remainder&(1<<(shift+12)) != 0 {
			remainder ^= versionGeneratorPolynomial << shift
		}
	}
	return (version << 12) | remainder
}

func drawFormatBits(modules []bool, size int, level Level, mask int) {
	bits := encodeFormatBits(level, mask)
	bit := func(bitPosition int) bool {
		return (bits>>bitPosition)&1 == 1
	}

	// Copy 1 around top-left finder pattern.
	for i := range 6 {
		modules[i*size+8] = bit(i)
	}
	modules[7*size+8] = bit(6)
	modules[8*size+8] = bit(7)
	modules[8*size+7] = bit(8)
	for i := 9; i < 15; i++ {
		modules[8*size+(14-i)] = bit(i)
	}

	// Copy 2 split along top-right and bottom-left separators.
	for i := range 8 {
		modules[8*size+(size-1-i)] = bit(i)
	}
	for i := 8; i < 15; i++ {
		modules[(size-15+i)*size+8] = bit(i)
	}
}

func penaltyScore(modules []bool, size int) int {
	penalty := 0

	// Rule 1: runs of 5+ consecutive same-color modules in rows and columns.
	for row := range size {
		penalty += scoreLineRuns(modules, size, row, true)
		penalty += scoreLineRuns(modules, size, row, false)
	}

	// Rule 2: 2x2 blocks of identical color.
	for row := range size - 1 {
		for column := range size - 1 {
			color := modules[row*size+column]
			if modules[row*size+column+1] == color &&
				modules[(row+1)*size+column] == color &&
				modules[(row+1)*size+column+1] == color {
				penalty += 3
			}
		}
	}

	// Rule 3: 1:1:3:1:1 finder-like pattern preceded or followed by 4 light modules.
	for line := range size {
		penalty += scoreFinderPatternRuns(modules, size, line, true)
		penalty += scoreFinderPatternRuns(modules, size, line, false)
	}

	// Rule 4: balance of dark modules around 50%.
	darkCount := 0
	for _, dark := range modules {
		if dark {
			darkCount++
		}
	}
	totalModules := size * size
	deviationSteps := absInt(darkCount*20-totalModules*10) / totalModules
	penalty += deviationSteps * 10

	return penalty
}

func scoreLineRuns(modules []bool, size, line int, horizontal bool) int {
	penalty := 0
	runColor := false
	runLength := 0
	for i := range size {
		var color bool
		if horizontal {
			color = modules[line*size+i]
		} else {
			color = modules[i*size+line]
		}
		if i > 0 && color == runColor {
			runLength++
			if runLength == 5 {
				penalty += 3
			} else if runLength > 5 {
				penalty++
			}
		} else {
			runColor = color
			runLength = 1
		}
	}
	return penalty
}

var (
	finderSequenceA = [11]bool{true, false, true, true, true, false, true, false, false, false, false}
	finderSequenceB = [11]bool{false, false, false, false, true, false, true, true, true, false, true}
)

func scoreFinderPatternRuns(modules []bool, size, line int, horizontal bool) int {
	if size < 11 {
		return 0
	}
	penalty := 0
	for start := range size - 10 {
		matchA := true
		matchB := true
		for offset := range 11 {
			var color bool
			if horizontal {
				color = modules[line*size+start+offset]
			} else {
				color = modules[(start+offset)*size+line]
			}
			if color != finderSequenceA[offset] {
				matchA = false
			}
			if color != finderSequenceB[offset] {
				matchB = false
			}
			if !matchA && !matchB {
				break
			}
		}
		if matchA {
			penalty += 40
		}
		if matchB {
			penalty += 40
		}
	}
	return penalty
}

func absInt(value int) int {
	if value < 0 {
		return -value
	}
	return value
}
