// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package qr

import (
	"fmt"
	"math/bits"
	"regexp"
	"slices"
	"strings"
)

var ansiEscapePattern = regexp.MustCompile(`\x1b\[[0-9;]*m`)

type decodedSymbol struct {
	Version int
	Level   Level
	Mask    int
	Payload []byte
}

func parseRenderedUnicode(rendered string, expectColor bool) ([][]bool, int, error) {
	if expectColor {
		if !strings.Contains(rendered, ansiBlackOnBrightWhite) || !strings.Contains(rendered, ansiReset) {
			return nil, 0, fmt.Errorf("expected ANSI color sequences in colored output")
		}
	} else if strings.Contains(rendered, "\x1b") {
		return nil, 0, fmt.Errorf("unexpected ANSI escape sequence in non-color output")
	}

	rawLines := strings.Split(strings.TrimSuffix(rendered, "\n"), "\n")
	if len(rawLines) == 0 {
		return nil, 0, fmt.Errorf("empty rendered QR output")
	}

	strippedLines := make([]string, len(rawLines))
	for i, line := range rawLines {
		if expectColor {
			if !strings.HasPrefix(line, ansiBlackOnBrightWhite) || !strings.HasSuffix(line, ansiReset) {
				return nil, 0, fmt.Errorf("line %d missing expected black-on-white ANSI wrapper", i)
			}
		}
		strippedLines[i] = ansiEscapePattern.ReplaceAllString(line, "")
	}

	width := len([]rune(strippedLines[0]))
	if width == 0 {
		return nil, 0, fmt.Errorf("line 0 is empty")
	}

	rows := make([][]bool, 0, len(strippedLines)*2)
	for lineIndex, line := range strippedLines {
		runes := []rune(line)
		if len(runes) != width {
			return nil, 0, fmt.Errorf("line %d width mismatch: got %d, want %d", lineIndex, len(runes), width)
		}
		topRow := make([]bool, width)
		bottomRow := make([]bool, width)
		for column, ch := range runes {
			switch ch {
			case '█':
				topRow[column] = true
				bottomRow[column] = true
			case '▀':
				topRow[column] = true
			case '▄':
				bottomRow[column] = true
			case ' ':
			default:
				return nil, 0, fmt.Errorf("unexpected rune %q at line %d col %d", ch, lineIndex, column)
			}
		}
		rows = append(rows, topRow, bottomRow)
	}

	// If the bottom half of the final terminal line is all-light padding, trim it to square when odd.
	if len(rows) == width+1 {
		for _, cell := range rows[len(rows)-1] {
			if cell {
				return nil, 0, fmt.Errorf("trailing half-row contains dark modules")
			}
		}
		rows = rows[:len(rows)-1]
	}
	if len(rows) != width {
		return nil, 0, fmt.Errorf("decoded grid is not square: %d rows x %d cols", len(rows), width)
	}

	return stripAndVerifyQuietZone(rows)
}

func parseRenderedASCII(rendered string, expectColor bool) ([][]bool, int, error) {
	if !expectColor && strings.Contains(rendered, "\x1b") {
		return nil, 0, fmt.Errorf("unexpected ANSI escape sequence in non-color ASCII output")
	}
	rawLines := strings.Split(strings.TrimSuffix(rendered, "\n"), "\n")
	if len(rawLines) == 0 {
		return nil, 0, fmt.Errorf("empty ASCII QR output")
	}

	height := len(rawLines)
	rows := make([][]bool, height)
	for rowIndex, rawLine := range rawLines {
		line := ansiEscapePattern.ReplaceAllString(rawLine, "")
		if len(line)%2 != 0 {
			return nil, 0, fmt.Errorf("ASCII line %d has odd length %d", rowIndex, len(line))
		}
		width := len(line) / 2
		if width != height {
			return nil, 0, fmt.Errorf("ASCII grid not square at line %d: width=%d height=%d", rowIndex, width, height)
		}
		row := make([]bool, width)
		for column := range width {
			pair := line[column*2 : column*2+2]
			switch pair {
			case "##":
				row[column] = true
			case "  ":
			default:
				return nil, 0, fmt.Errorf("unexpected ASCII module %q at (%d,%d)", pair, rowIndex, column)
			}
		}
		rows[rowIndex] = row
	}
	return stripAndVerifyQuietZone(rows)
}

func stripAndVerifyQuietZone(padded [][]bool) ([][]bool, int, error) {
	total := len(padded)
	topBorder := 0
	for topBorder < total && allFalse(padded[topBorder]) {
		topBorder++
	}
	bottomBorder := 0
	for bottomBorder < total && allFalse(padded[total-1-bottomBorder]) {
		bottomBorder++
	}
	leftBorder := total
	rightBorder := total
	for row := range total {
		left := 0
		for left < total && !padded[row][left] {
			left++
		}
		if left < leftBorder {
			leftBorder = left
		}
		right := 0
		for right < total && !padded[row][total-1-right] {
			right++
		}
		if right < rightBorder {
			rightBorder = right
		}
	}

	quietZone := min(topBorder, bottomBorder, leftBorder, rightBorder)
	if quietZone < DefaultQuietZone {
		return nil, 0, fmt.Errorf("quiet zone too small: top=%d bottom=%d left=%d right=%d", topBorder, bottomBorder, leftBorder, rightBorder)
	}
	if topBorder != bottomBorder || leftBorder != rightBorder || topBorder != leftBorder {
		return nil, 0, fmt.Errorf("asymmetric quiet zone: top=%d bottom=%d left=%d right=%d", topBorder, bottomBorder, leftBorder, rightBorder)
	}

	size := total - 2*quietZone
	matrix := make([][]bool, size)
	for row := range size {
		matrix[row] = slices.Clone(padded[row+quietZone][quietZone : quietZone+size])
	}
	return matrix, quietZone, nil
}

func allFalse(row []bool) bool {
	for _, value := range row {
		if value {
			return false
		}
	}
	return true
}

// decodeMatrix performs a full, independent ISO/IEC 18004 verification and Byte-mode decode.
func decodeMatrix(matrix [][]bool) (decodedSymbol, error) {
	size := len(matrix)
	if size < 21 || (size-17)%4 != 0 {
		return decodedSymbol{}, fmt.Errorf("invalid QR matrix dimension %d", size)
	}
	version := (size - 17) / 4
	if version < minVersion || version > maxVersion {
		return decodedSymbol{}, fmt.Errorf("invalid QR version %d", version)
	}

	if err := verifyFunctionPatterns(matrix, size, version); err != nil {
		return decodedSymbol{}, err
	}

	level, mask, err := readAndVerifyFormatInfo(matrix, size)
	if err != nil {
		return decodedSymbol{}, err
	}

	if version >= 7 {
		if err := readAndVerifyVersionInfo(matrix, size, version); err != nil {
			return decodedSymbol{}, err
		}
	}

	functionMask := buildFunctionMask(size, version)
	rawBits := extractDataBits(matrix, functionMask, size, mask)
	codewords := bitsToBytes(rawBits, totalCodewordsByVersion[version])

	dataBytes, err := deinterleaveAndCorrect(codewords, version, level)
	if err != nil {
		return decodedSymbol{}, err
	}

	payload, err := decodeByteModeData(dataBytes, version)
	if err != nil {
		return decodedSymbol{}, err
	}

	return decodedSymbol{
		Version: version,
		Level:   level,
		Mask:    mask,
		Payload: payload,
	}, nil
}

func verifyFunctionPatterns(matrix [][]bool, size, version int) error {
	// Verify three 7x7 finder patterns and 1-module separators.
	finderOrigins := [][2]int{{0, 0}, {0, size - 7}, {size - 7, 0}}
	for _, origin := range finderOrigins {
		for deltaRow := -1; deltaRow <= 7; deltaRow++ {
			for deltaCol := -1; deltaCol <= 7; deltaCol++ {
				row := origin[0] + deltaRow
				column := origin[1] + deltaCol
				if row < 0 || column < 0 || row >= size || column >= size {
					continue
				}
				distance := max(absInt(deltaRow-3), absInt(deltaCol-3))
				want := distance != 2 && distance != 4
				if matrix[row][column] != want {
					return fmt.Errorf("finder/separator mismatch at (%d,%d): got %v, want %v", row, column, matrix[row][column], want)
				}
			}
		}
	}

	// Verify timing patterns.
	for i := 8; i < size-8; i++ {
		want := i%2 == 0
		if matrix[6][i] != want {
			return fmt.Errorf("horizontal timing mismatch at (6,%d)", i)
		}
		if matrix[i][6] != want {
			return fmt.Errorf("vertical timing mismatch at (%d,6)", i)
		}
	}

	// Verify dark module.
	if !matrix[size-8][8] {
		return fmt.Errorf("dark module at (%d,8) is light", size-8)
	}

	// Verify alignment patterns.
	coords := alignmentCoordinatesByVersion[version]
	if len(coords) > 0 {
		lastCoord := coords[len(coords)-1]
		for _, centerRow := range coords {
			for _, centerCol := range coords {
				if (centerRow == coords[0] && centerCol == coords[0]) ||
					(centerRow == coords[0] && centerCol == lastCoord) ||
					(centerRow == lastCoord && centerCol == coords[0]) {
					continue
				}
				for deltaRow := -2; deltaRow <= 2; deltaRow++ {
					for deltaCol := -2; deltaCol <= 2; deltaCol++ {
						distance := max(absInt(deltaRow), absInt(deltaCol))
						want := distance != 1
						if matrix[centerRow+deltaRow][centerCol+deltaCol] != want {
							return fmt.Errorf("alignment pattern mismatch at (%d,%d)", centerRow+deltaRow, centerCol+deltaCol)
						}
					}
				}
			}
		}
	}
	return nil
}

func readAndVerifyFormatInfo(matrix [][]bool, size int) (Level, int, error) {
	copy1 := 0
	for i := range 6 {
		if matrix[i][8] {
			copy1 |= 1 << i
		}
	}
	if matrix[7][8] {
		copy1 |= 1 << 6
	}
	if matrix[8][8] {
		copy1 |= 1 << 7
	}
	if matrix[8][7] {
		copy1 |= 1 << 8
	}
	for i := 9; i < 15; i++ {
		if matrix[8][14-i] {
			copy1 |= 1 << i
		}
	}

	copy2 := 0
	for i := range 8 {
		if matrix[8][size-1-i] {
			copy2 |= 1 << i
		}
	}
	for i := 8; i < 15; i++ {
		if matrix[size-15+i][8] {
			copy2 |= 1 << i
		}
	}

	if copy1 != copy2 {
		return 0, 0, fmt.Errorf("format copies disagree: copy1=0x%04X copy2=0x%04X", copy1, copy2)
	}

	level1, mask1, dist1, err := decodeBCHFormat(copy1)
	if err != nil {
		return 0, 0, fmt.Errorf("decode format copy 1: %w", err)
	}
	if dist1 != 0 {
		return 0, 0, fmt.Errorf("format bits have non-zero BCH distance %d", dist1)
	}
	return level1, mask1, nil
}

func decodeBCHFormat(raw int) (Level, int, int, error) {
	bestDist := 16
	bestLevel := LevelM
	bestMask := 0
	for _, candidateLevel := range []Level{LevelL, LevelM, LevelQ, LevelH} {
		for candidateMask := range 8 {
			expected := encodeFormatBits(candidateLevel, candidateMask)
			distance := bits.OnesCount(uint(raw ^ expected))
			if distance < bestDist {
				bestDist = distance
				bestLevel = candidateLevel
				bestMask = candidateMask
			}
		}
	}
	if bestDist > 3 {
		return 0, 0, bestDist, fmt.Errorf("unrecoverable format bits 0x%04X", raw)
	}
	return bestLevel, bestMask, bestDist, nil
}

func readAndVerifyVersionInfo(matrix [][]bool, size, expectedVersion int) error {
	topRight := 0
	bottomLeft := 0
	for i := range 18 {
		a := size - 11 + i%3
		b := i / 3
		if matrix[b][a] {
			topRight |= 1 << i
		}
		if matrix[a][b] {
			bottomLeft |= 1 << i
		}
	}
	if topRight != bottomLeft {
		return fmt.Errorf("version copies disagree: topRight=0x%05X bottomLeft=0x%05X", topRight, bottomLeft)
	}
	expected := encodeVersionBits(expectedVersion)
	if topRight != expected {
		return fmt.Errorf("version info mismatch: got 0x%05X, want 0x%05X", topRight, expected)
	}
	return nil
}

func buildFunctionMask(size, version int) []bool {
	dummy := make([]bool, size*size)
	functionMask := make([]bool, size*size)
	drawFunctionPatterns(dummy, functionMask, size, version)
	return functionMask
}

func extractDataBits(matrix [][]bool, functionMask []bool, size, mask int) []bool {
	out := make([]bool, 0, size*size)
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
				if functionMask[row*size+column] {
					continue
				}
				bit := matrix[row][column]
				if maskPredicate(mask, row, column) {
					bit = !bit
				}
				out = append(out, bit)
			}
		}
		upward = !upward
	}
	return out
}

func bitsToBytes(bitsList []bool, expectedCodewords int) []byte {
	out := make([]byte, expectedCodewords)
	for cwIndex := range expectedCodewords {
		var value byte
		for bitIndex := range 8 {
			offset := cwIndex*8 + bitIndex
			if offset < len(bitsList) && bitsList[offset] {
				value |= 1 << (7 - bitIndex)
			}
		}
		out[cwIndex] = value
	}
	return out
}

func deinterleaveAndCorrect(codewords []byte, version int, level Level) ([]byte, error) {
	spec := ecSpecsByLevel[level][version]
	blockCount := spec.blockCount
	ecCount := spec.errorCorrectionCodewords
	totalData := dataCodewordCount(version, level)

	shortCount := blockCount - totalData%blockCount
	shortDataLen := totalData / blockCount
	maxDataLen := shortDataLen
	if shortCount < blockCount {
		maxDataLen++
	}

	blocks := make([][]byte, blockCount)
	for b := range blockCount {
		dataLen := shortDataLen
		if b >= shortCount {
			dataLen++
		}
		blocks[b] = make([]byte, dataLen+ecCount)
	}

	position := 0
	for column := range maxDataLen {
		for b := range blockCount {
			dataLen := len(blocks[b]) - ecCount
			if column < dataLen {
				blocks[b][column] = codewords[position]
				position++
			}
		}
	}
	for column := range ecCount {
		for b := range blockCount {
			dataLen := len(blocks[b]) - ecCount
			blocks[b][dataLen+column] = codewords[position]
			position++
		}
	}

	dataOut := make([]byte, 0, totalData)
	for b, block := range blocks {
		corrected, err := rsDecodeBlock(block, ecCount)
		if err != nil {
			return nil, fmt.Errorf("block %d RS decode failed: %w", b, err)
		}
		dataLen := len(block) - ecCount
		dataOut = append(dataOut, corrected[:dataLen]...)
	}
	return dataOut, nil
}

func gfInverse(value byte) byte {
	if value == 0 {
		panic("gfInverse(0)")
	}
	return gfExp[255-int(gfLog[value])]
}

func rsSyndromes(codeword []byte, ecCount int) ([]byte, bool) {
	syndromes := make([]byte, ecCount)
	allZero := true
	for i := range ecCount {
		root := gfExp[i]
		acc := byte(0)
		for _, b := range codeword {
			acc = gfMul(acc, root) ^ b
		}
		syndromes[i] = acc
		if acc != 0 {
			allZero = false
		}
	}
	return syndromes, allZero
}

func rsDecodeBlock(codeword []byte, ecCount int) ([]byte, error) {
	syndromes, clean := rsSyndromes(codeword, ecCount)
	if clean {
		return codeword, nil
	}

	// Berlekamp-Massey algorithm to find the error locator polynomial.
	locator := []byte{1}
	prev := []byte{1}
	locatorDegree := 0
	shiftStep := 1
	prevDiscrepancy := byte(1)

	for step := range ecCount {
		discrepancy := syndromes[step]
		for i := 1; i <= locatorDegree && i < len(locator); i++ {
			discrepancy ^= gfMul(locator[i], syndromes[step-i])
		}
		if discrepancy == 0 {
			shiftStep++
			continue
		}

		saved := slices.Clone(locator)
		scale := gfMul(discrepancy, gfInverse(prevDiscrepancy))
		neededLen := max(len(locator), len(prev)+shiftStep)
		if len(locator) < neededLen {
			extended := make([]byte, neededLen)
			copy(extended, locator)
			locator = extended
		}
		for i, coeff := range prev {
			locator[i+shiftStep] ^= gfMul(scale, coeff)
		}
		if 2*locatorDegree <= step {
			locatorDegree = step + 1 - locatorDegree
			prev = saved
			prevDiscrepancy = discrepancy
			shiftStep = 1
		} else {
			shiftStep++
		}
	}

	errorCount := len(locator) - 1
	for errorCount > 0 && locator[errorCount] == 0 {
		errorCount--
	}
	locator = locator[:errorCount+1]
	if errorCount*2 > ecCount {
		return nil, fmt.Errorf("too many errors (%d) for %d EC codewords", errorCount, ecCount)
	}

	// Chien search for roots of locator(X^-1) = 0 across codeword powers p = 0..n-1.
	n := len(codeword)
	errorPowers := make([]int, 0, errorCount)
	for power := range n {
		xInv := gfInverse(gfExp[power%255])
		eval := byte(0)
		xPow := byte(1)
		for _, coeff := range locator {
			eval ^= gfMul(coeff, xPow)
			xPow = gfMul(xPow, xInv)
		}
		if eval == 0 {
			errorPowers = append(errorPowers, power)
		}
	}
	if len(errorPowers) != errorCount {
		return nil, fmt.Errorf("chien search found %d roots, expected %d", len(errorPowers), errorCount)
	}

	// Compute error evaluator polynomial Omega(x) = (S(x) * Lambda(x)) mod x^ecCount.
	omega := make([]byte, ecCount)
	for k := range ecCount {
		sum := byte(0)
		for i := 0; i <= k && i < len(locator); i++ {
			sum ^= gfMul(syndromes[k-i], locator[i])
		}
		omega[k] = sum
	}

	// Forney error magnitude calculation and correction.
	corrected := slices.Clone(codeword)
	for _, power := range errorPowers {
		x := gfExp[power%255]
		xInv := gfInverse(x)

		omegaVal := byte(0)
		xPow := byte(1)
		for _, coeff := range omega {
			omegaVal ^= gfMul(coeff, xPow)
			xPow = gfMul(xPow, xInv)
		}

		derivVal := byte(0)
		xPowEven := byte(1)
		xInvSq := gfMul(xInv, xInv)
		for i := 1; i < len(locator); i += 2 {
			derivVal ^= gfMul(locator[i], xPowEven)
			xPowEven = gfMul(xPowEven, xInvSq)
		}
		if derivVal == 0 {
			return nil, fmt.Errorf("zero derivative in Forney step")
		}

		magnitude := gfMul(x, gfMul(omegaVal, gfInverse(derivVal)))
		corrected[n-1-power] ^= magnitude
	}

	if _, ok := rsSyndromes(corrected, ecCount); !ok {
		return nil, fmt.Errorf("post-correction syndrome verification failed")
	}
	return corrected, nil
}

func decodeByteModeData(dataCodewords []byte, version int) ([]byte, error) {
	bitsList := make([]bool, 0, len(dataCodewords)*8)
	for _, codeword := range dataCodewords {
		for shift := 7; shift >= 0; shift-- {
			bitsList = append(bitsList, (codeword>>shift)&1 == 1)
		}
	}

	cursor := 0
	readBits := func(count int) (int, error) {
		if cursor+count > len(bitsList) {
			return 0, fmt.Errorf("unexpected end of data bitstream")
		}
		value := 0
		for range count {
			value <<= 1
			if bitsList[cursor] {
				value |= 1
			}
			cursor++
		}
		return value, nil
	}

	mode, err := readBits(4)
	if err != nil {
		return nil, err
	}
	if mode != byteModeIndicator {
		return nil, fmt.Errorf("unexpected QR mode indicator 0x%X (want byte mode 0x4)", mode)
	}

	countBits := byteCharacterCountBits(version)
	length, err := readBits(countBits)
	if err != nil {
		return nil, err
	}

	payload := make([]byte, length)
	for i := range length {
		b, readErr := readBits(8)
		if readErr != nil {
			return nil, readErr
		}
		payload[i] = byte(b)
	}

	// Verify terminator (up to 4 zero bits) and alternating 0xEC / 0x11 pad bytes.
	remaining := len(bitsList) - cursor
	terminatorLen := min(4, remaining)
	term, err := readBits(terminatorLen)
	if err != nil {
		return nil, err
	}
	if term != 0 {
		return nil, fmt.Errorf("non-zero terminator bits: %d", term)
	}
	for cursor%8 != 0 {
		padBit, readErr := readBits(1)
		if readErr != nil {
			return nil, readErr
		}
		if padBit != 0 {
			return nil, fmt.Errorf("non-zero byte alignment padding bit")
		}
	}

	expectedPads := [2]int{0xEC, 0x11}
	for padIndex := 0; cursor < len(bitsList); padIndex++ {
		padByte, readErr := readBits(8)
		if readErr != nil {
			return nil, readErr
		}
		if padByte != expectedPads[padIndex%2] {
			return nil, fmt.Errorf("unexpected pad byte 0x%02X at pad index %d", padByte, padIndex)
		}
	}

	return payload, nil
}
