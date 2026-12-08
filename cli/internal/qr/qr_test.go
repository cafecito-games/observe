// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package qr

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestISO18004TableInvariants(t *testing.T) {
	for version := minVersion; version <= maxVersion; version++ {
		size := matrixSize(version)
		functionMask := buildFunctionMask(size, version)

		freeModules := 0
		for _, reserved := range functionMask {
			if !reserved {
				freeModules++
			}
		}

		wantModules := totalCodewordsByVersion[version]*8 + remainderBitsByVersion[version]
		assert.Equal(t, wantModules, freeModules, "version=%d", version)

		for _, level := range []Level{LevelL, LevelM, LevelQ, LevelH} {
			spec := ecSpecsByLevel[level][version]
			assert.Positive(t, spec.blockCount, "version=%d level=%s", version, level)
			assert.Positive(t, spec.errorCorrectionCodewords, "version=%d level=%s", version, level)

			dataCW := dataCodewordCount(version, level)
			assert.Positive(t, dataCW, "version=%d level=%s", version, level)
			assert.GreaterOrEqual(t, dataCW, spec.blockCount, "version=%d level=%s", version, level)
		}
	}

	for _, level := range []Level{LevelL, LevelM, LevelQ, LevelH} {
		previousCapacity := -1
		for version := minVersion; version <= maxVersion; version++ {
			capacity := (dataCodewordCount(version, level)*8 - 4 - byteCharacterCountBits(version)) / 8
			assert.Greater(t, capacity, previousCapacity, "level=%s version=%d", level, version)
			previousCapacity = capacity
		}
	}
}

func TestISO18004FormatAndVersionVectors(t *testing.T) {
	assert.Equal(t, 0x77C4, encodeFormatBits(LevelL, 0))
	assert.Equal(t, 0x5412, encodeFormatBits(LevelM, 0))
	assert.Equal(t, 0x2EDA, encodeFormatBits(LevelQ, 6))
	assert.Equal(t, 0x07C94, encodeVersionBits(7))
}

func TestEncodeRenderAndDecodeRoundTrip(t *testing.T) {
	longURL := "observe://enroll?code=AbCdEfGhIjKlMnOpQrStUvWxYz012345&fp=sha256%3A0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef&url=https%3A%2F%2Fobserve.prod.example.com%3A8443%2Ftelemetry"
	binaryPayload := make([]byte, 256)
	for i := range binaryPayload {
		binaryPayload[i] = byte(i)
	}

	cases := []struct {
		name    string
		payload []byte
		level   Level
		minVer  int
	}{
		{name: "empty", payload: []byte{}, level: LevelM, minVer: 1},
		{name: "short ascii", payload: []byte("HELLO WORLD"), level: LevelM, minVer: 1},
		{name: "v9 boundary", payload: bytes.Repeat([]byte("A"), 180), level: LevelM, minVer: 9},
		{name: "v10 16-bit count boundary", payload: bytes.Repeat([]byte("B"), 181), level: LevelM, minVer: 10},
		{name: "typical enrollment payload", payload: []byte(longURL), level: LevelM, minVer: 8},
		{name: "350 byte enrollment payload", payload: []byte(longURL + "&extra=" + strings.Repeat("x", 150)), level: LevelM, minVer: 13},
		{name: "all byte values 0x00..0xFF", payload: binaryPayload, level: LevelM, minVer: 12},
		{name: "utf8 text", payload: []byte("observe://enroll?url=https://example.com&note=café-🚀"), level: LevelM, minVer: 3},
		{name: "level L", payload: []byte(longURL), level: LevelL, minVer: 7},
		{name: "level Q", payload: []byte(longURL), level: LevelQ, minVer: 10},
		{name: "level H", payload: []byte(longURL), level: LevelH, minVer: 12},
		{name: "high version v20+", payload: bytes.Repeat([]byte("Z"), 700), level: LevelM, minVer: 21},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			code, err := Encode(tc.payload, tc.level)
			require.NoError(t, err)
			assert.GreaterOrEqual(t, code.Version, tc.minVer)

			// Uncolored Unicode half-block output.
			plainUnicode := Render(code, RenderOptions{NoColor: true})
			matrix, quietZone, err := parseRenderedUnicode(plainUnicode, false)
			require.NoError(t, err)
			assert.Equal(t, DefaultQuietZone, quietZone)
			decoded, err := decodeMatrix(matrix)
			require.NoError(t, err)
			assert.Equal(t, code.Version, decoded.Version)
			assert.Equal(t, tc.level, decoded.Level)
			assert.Equal(t, code.Mask, decoded.Mask)
			assert.Equal(t, tc.payload, decoded.Payload)

			// Colored Unicode half-block output.
			coloredUnicode := Render(code, RenderOptions{NoColor: false})
			coloredMatrix, coloredQZ, err := parseRenderedUnicode(coloredUnicode, true)
			require.NoError(t, err)
			assert.Equal(t, DefaultQuietZone, coloredQZ)
			decodedColored, err := decodeMatrix(coloredMatrix)
			require.NoError(t, err)
			assert.Equal(t, tc.payload, decodedColored.Payload)

			// ASCII fallback output.
			asciiOutput := Render(code, RenderOptions{ASCII: true, NoColor: true})
			asciiMatrix, asciiQZ, err := parseRenderedASCII(asciiOutput, false)
			require.NoError(t, err)
			assert.Equal(t, DefaultQuietZone, asciiQZ)
			decodedASCII, err := decodeMatrix(asciiMatrix)
			require.NoError(t, err)
			assert.Equal(t, tc.payload, decodedASCII.Payload)
		})
	}
}

func TestDecodeRecoversFromErrorsUnderLevelM(t *testing.T) {
	payload := "observe://enroll?code=7QK4M2PDX9VT&fp=sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef&url=https://observe.example.com:8443"
	code, err := EncodeString(payload, LevelM)
	require.NoError(t, err)

	rendered := Render(code, RenderOptions{NoColor: true})
	matrix, _, err := parseRenderedUnicode(rendered, false)
	require.NoError(t, err)

	// Flip 4 non-function modules across different rows/columns to verify Level M
	// Reed-Solomon error correction recovers the exact enrollment payload.
	functionMask := buildFunctionMask(code.Size, code.Version)
	flipped := 0
	for row := code.Size - 1; row >= 0 && flipped < 4; row -= 7 {
		for column := code.Size - 1; column >= 0 && flipped < 4; column -= 11 {
			if !functionMask[row*code.Size+column] {
				matrix[row][column] = !matrix[row][column]
				flipped++
			}
		}
	}
	require.Equal(t, 4, flipped)

	decoded, err := decodeMatrix(matrix)
	require.NoError(t, err)
	assert.Equal(t, []byte(payload), decoded.Payload)
}

func TestEncodeErrorsAndEdgeCases(t *testing.T) {
	_, err := Encode(make([]byte, 2332), LevelM)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "exceeds maximum capacity")

	_, err = Encode([]byte("hi"), Level(99))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unsupported error correction level")

	assert.Empty(t, Render(nil, RenderOptions{}))
	assert.Equal(t, "M", LevelM.String())
	assert.Equal(t, "unknown", Level(99).String())

	// Custom quiet zone >= 4 works cleanly too.
	code, err := EncodeString("ok", LevelM)
	require.NoError(t, err)
	out := Render(code, RenderOptions{QuietZone: 6, NoColor: true})
	_, quietZone, err := parseRenderedUnicode(out, false)
	require.NoError(t, err)
	assert.Equal(t, 6, quietZone)
}

func TestTerminalEnvironmentDetection(t *testing.T) {
	envMap := func(values map[string]string) func(string) string {
		return func(key string) string {
			return values[key]
		}
	}

	assert.True(t, SupportsUnicodeEnv(envMap(map[string]string{})))
	assert.True(t, SupportsUnicodeEnv(envMap(map[string]string{"LANG": "en_US.UTF-8", "TERM": "xterm-256color"})))
	assert.True(t, SupportsUnicodeEnv(envMap(map[string]string{"LC_ALL": "C.utf8"})))
	assert.False(t, SupportsUnicodeEnv(envMap(map[string]string{"TERM": "dumb", "LANG": "en_US.UTF-8"})))
	assert.False(t, SupportsUnicodeEnv(envMap(map[string]string{"TERM": "DUMB"})))
	assert.False(t, SupportsUnicodeEnv(envMap(map[string]string{"LC_ALL": "C", "LANG": "en_US.UTF-8"})))
	assert.False(t, SupportsUnicodeEnv(envMap(map[string]string{"LANG": "POSIX"})))
	assert.False(t, SupportsUnicodeEnv(envMap(map[string]string{"LANG": "en_US.ISO-8859-1"})))

	var buffer bytes.Buffer
	assert.False(t, ShouldUseColorEnv(&buffer, envMap(map[string]string{})))
	assert.False(t, IsTerminalWriter(&buffer))

	devNull, err := os.Open(os.DevNull)
	require.NoError(t, err)
	defer func() { _ = devNull.Close() }()
	assert.False(t, IsTerminalWriter(devNull))

	regularFile, err := os.CreateTemp(t.TempDir(), "qr-out-*")
	require.NoError(t, err)
	defer func() { _ = regularFile.Close() }()
	assert.False(t, IsTerminalWriter(regularFile))

	assert.False(t, ShouldUseColorEnv(regularFile, envMap(map[string]string{"NO_COLOR": "1"})))
	assert.False(t, ShouldUseColorEnv(regularFile, envMap(map[string]string{"TERM": "dumb"})))
	assert.Equal(t, "L", LevelL.String())
	assert.Equal(t, "M", LevelM.String())
	assert.Equal(t, "Q", LevelQ.String())
	assert.Equal(t, "H", LevelH.String())
}

func TestRenderedFinderOrientation(t *testing.T) {
	code, err := EncodeString("HELLO WORLD", LevelM)
	require.NoError(t, err)

	ascii := Render(code, RenderOptions{ASCII: true, NoColor: true})
	lines := strings.Split(strings.TrimSuffix(ascii, "\n"), "\n")
	require.Len(t, lines, code.Size+8)

	// First 4 rows must be pure quiet zone spaces.
	blankRow := strings.Repeat("  ", code.Size+8)
	for row := range 4 {
		assert.Equal(t, blankRow, lines[row], "top quiet zone row=%d", row)
		assert.Equal(t, blankRow, lines[len(lines)-1-row], "bottom quiet zone row=%d", row)
	}

	// Row index 4 (first matrix row) starts with 4 quiet modules, 7 dark modules (top-left finder),
	// and ends with 7 dark modules (top-right finder) followed by 4 quiet modules.
	topFinderEdge := strings.Repeat("#", 14)
	assert.True(t, strings.HasPrefix(lines[4], "        "+topFinderEdge))
	assert.True(t, strings.HasSuffix(lines[4], topFinderEdge+"        "))

	// Bottom matrix row (index len-5) has bottom-left finder on left, and NO finder on right.
	assert.True(t, strings.HasPrefix(lines[len(lines)-5], "        "+topFinderEdge))
	assert.False(t, strings.HasSuffix(lines[len(lines)-5], topFinderEdge+"        "))
}
