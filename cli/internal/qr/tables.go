// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package qr

// Level selects the ISO/IEC 18004 Reed-Solomon error correction recovery level.
type Level uint8

const (
	// LevelL recovers approximately 7% of damaged codewords.
	LevelL Level = iota
	// LevelM recovers approximately 15% of damaged codewords.
	LevelM
	// LevelQ recovers approximately 25% of damaged codewords.
	LevelQ
	// LevelH recovers approximately 30% of damaged codewords.
	LevelH
)

const (
	minVersion = 1
	maxVersion = 40

	byteModeIndicator = 0x4

	formatGeneratorPolynomial  = 0x537
	formatMaskPattern          = 0x5412
	versionGeneratorPolynomial = 0x1F25

	gfPrimitivePolynomial = 0x11D
)

// String returns the single-letter ISO/IEC 18004 name of the error correction level.
func (l Level) String() string {
	switch l {
	case LevelL:
		return "L"
	case LevelM:
		return "M"
	case LevelQ:
		return "Q"
	case LevelH:
		return "H"
	default:
		return "unknown"
	}
}

func (l Level) valid() bool {
	return l <= LevelH
}

func (l Level) formatBits() int {
	switch l {
	case LevelL:
		return 1
	case LevelM:
		return 0
	case LevelQ:
		return 3
	case LevelH:
		return 2
	default:
		return -1
	}
}

type blockSpec struct {
	errorCorrectionCodewords int
	blockCount               int
}

// totalCodewordsByVersion stores total data plus error correction codewords per ISO/IEC 18004 Table 1.
var totalCodewordsByVersion = [maxVersion + 1]int{
	0,
	26, 44, 70, 100, 134, 172, 196, 242, 292, 346,
	404, 466, 532, 581, 655, 733, 815, 901, 991, 1085,
	1156, 1258, 1364, 1474, 1588, 1706, 1828, 1921, 2051, 2185,
	2323, 2465, 2611, 2761, 2876, 3034, 3196, 3362, 3532, 3706,
}

// remainderBitsByVersion stores the trailing unused module bits per symbol version.
var remainderBitsByVersion = [maxVersion + 1]int{
	0,
	0, 7, 7, 7, 7, 7, 0, 0, 0, 0,
	0, 0, 0, 3, 3, 3, 3, 3, 3, 3,
	4, 4, 4, 4, 4, 4, 4, 3, 3, 3,
	3, 3, 3, 3, 0, 0, 0, 0, 0, 0,
}

// ecSpecsByLevel maps [Level][version] to its ISO/IEC 18004 Table 9 Reed-Solomon block layout.
var ecSpecsByLevel = [4][maxVersion + 1]blockSpec{
	LevelL: {
		{},
		{7, 1}, {10, 1}, {15, 1}, {20, 1}, {26, 1}, {18, 2}, {20, 2}, {24, 2}, {30, 2}, {18, 4},
		{20, 4}, {24, 4}, {26, 4}, {30, 4}, {22, 6}, {24, 6}, {28, 6}, {30, 6}, {28, 7}, {28, 8},
		{28, 8}, {28, 9}, {30, 9}, {30, 10}, {26, 12}, {28, 12}, {30, 12}, {30, 13}, {30, 14}, {30, 15},
		{30, 16}, {30, 17}, {30, 18}, {30, 19}, {30, 19}, {30, 20}, {30, 21}, {30, 22}, {30, 24}, {30, 25},
	},
	LevelM: {
		{},
		{10, 1}, {16, 1}, {26, 1}, {18, 2}, {24, 2}, {16, 4}, {18, 4}, {22, 4}, {22, 5}, {26, 5},
		{30, 5}, {22, 8}, {22, 9}, {24, 9}, {24, 10}, {28, 10}, {28, 11}, {26, 13}, {26, 14}, {26, 16},
		{26, 17}, {28, 17}, {28, 18}, {28, 20}, {28, 21}, {28, 23}, {28, 25}, {28, 26}, {28, 28}, {28, 29},
		{28, 31}, {28, 33}, {28, 35}, {28, 37}, {28, 38}, {28, 40}, {28, 43}, {28, 45}, {28, 47}, {28, 49},
	},
	LevelQ: {
		{},
		{13, 1}, {22, 1}, {18, 2}, {26, 2}, {18, 4}, {24, 4}, {18, 6}, {22, 6}, {20, 8}, {24, 8},
		{28, 8}, {26, 10}, {24, 12}, {20, 16}, {30, 12}, {24, 17}, {28, 16}, {28, 18}, {26, 21}, {30, 20},
		{28, 23}, {30, 23}, {30, 25}, {30, 27}, {30, 29}, {28, 34}, {30, 34}, {30, 35}, {30, 38}, {30, 40},
		{30, 43}, {30, 45}, {30, 48}, {30, 51}, {30, 53}, {30, 56}, {30, 59}, {30, 62}, {30, 65}, {30, 68},
	},
	LevelH: {
		{},
		{17, 1}, {28, 1}, {22, 2}, {16, 4}, {22, 4}, {28, 4}, {26, 5}, {26, 6}, {24, 8}, {28, 8},
		{24, 11}, {28, 11}, {22, 16}, {24, 16}, {24, 18}, {30, 16}, {28, 19}, {28, 21}, {26, 25}, {28, 25},
		{30, 25}, {24, 34}, {30, 30}, {30, 32}, {30, 35}, {30, 37}, {30, 40}, {30, 42}, {30, 45}, {30, 48},
		{30, 51}, {30, 54}, {30, 57}, {30, 60}, {30, 63}, {30, 66}, {30, 70}, {30, 74}, {30, 77}, {30, 81},
	},
}

// alignmentCoordinatesByVersion stores alignment pattern center coordinates from ISO/IEC 18004 Table E.1.
var alignmentCoordinatesByVersion = [maxVersion + 1][]int{
	nil,
	nil,
	{6, 18},
	{6, 22},
	{6, 26},
	{6, 30},
	{6, 34},
	{6, 22, 38},
	{6, 24, 42},
	{6, 26, 46},
	{6, 28, 50},
	{6, 30, 54},
	{6, 32, 58},
	{6, 34, 62},
	{6, 26, 46, 66},
	{6, 26, 48, 70},
	{6, 26, 50, 74},
	{6, 30, 54, 78},
	{6, 30, 56, 82},
	{6, 30, 58, 86},
	{6, 34, 62, 90},
	{6, 28, 50, 72, 94},
	{6, 26, 50, 74, 98},
	{6, 30, 54, 78, 102},
	{6, 28, 54, 80, 106},
	{6, 32, 58, 84, 110},
	{6, 30, 58, 86, 114},
	{6, 34, 62, 90, 118},
	{6, 26, 50, 74, 98, 122},
	{6, 30, 54, 78, 102, 126},
	{6, 26, 52, 78, 104, 130},
	{6, 30, 56, 82, 108, 134},
	{6, 34, 60, 86, 112, 138},
	{6, 30, 58, 86, 114, 142},
	{6, 34, 62, 90, 118, 146},
	{6, 30, 54, 78, 102, 126, 150},
	{6, 24, 50, 76, 102, 128, 154},
	{6, 28, 54, 80, 106, 132, 158},
	{6, 32, 58, 84, 110, 136, 162},
	{6, 26, 54, 82, 110, 138, 166},
	{6, 30, 58, 86, 114, 142, 170},
}

func matrixSize(version int) int {
	return 17 + 4*version
}

func byteCharacterCountBits(version int) int {
	if version <= 9 {
		return 8
	}
	return 16
}

func dataCodewordCount(version int, level Level) int {
	spec := ecSpecsByLevel[level][version]
	return totalCodewordsByVersion[version] - spec.errorCorrectionCodewords*spec.blockCount
}
