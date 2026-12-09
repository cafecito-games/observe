// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package protocol

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"testing"

	"github.com/stretchr/testify/require"
)

// referenceCoerceTypedValue is the decoder coerceTypedValue replaced: it routes
// every value through encoding/json. The fast paths are only admissible if they
// agree with it on every input, which TestCoerceTypedValueMatchesReference
// checks directly.
func referenceCoerceTypedValue(attrType string, rawValue json.RawMessage) any {
	switch normalizeAttrTypeForReference(attrType) {
	case "string":
		var str string
		if err := json.Unmarshal(rawValue, &str); err == nil {
			return str
		}
	case "integer", "int":
		var num json.Number
		decoder := json.NewDecoder(bytes.NewReader(rawValue))
		decoder.UseNumber()
		if err := decoder.Decode(&num); err == nil {
			if parsed, err := num.Int64(); err == nil {
				return parsed
			}
			if parsed, err := num.Float64(); err == nil {
				return int64(parsed)
			}
		}
	case "double", "float":
		var num json.Number
		decoder := json.NewDecoder(bytes.NewReader(rawValue))
		decoder.UseNumber()
		if err := decoder.Decode(&num); err == nil {
			if parsed, err := num.Float64(); err == nil {
				return parsed
			}
		}
	case "boolean", "bool":
		var flag bool
		if err := json.Unmarshal(rawValue, &flag); err == nil {
			return flag
		}
	case "array":
		var items []any
		decoder := json.NewDecoder(bytes.NewReader(rawValue))
		decoder.UseNumber()
		if err := decoder.Decode(&items); err == nil {
			for index, element := range items {
				items[index] = normalizeJSONValue(element)
			}
			return items
		}
	}

	var fallback any
	decoder := json.NewDecoder(bytes.NewReader(rawValue))
	decoder.UseNumber()
	if err := decoder.Decode(&fallback); err != nil {
		return string(rawValue)
	}
	return normalizeJSONValue(fallback)
}

func normalizeAttrTypeForReference(attrType string) string {
	lowered := make([]byte, 0, len(attrType))
	for index := range len(attrType) {
		char := attrType[index]
		if char >= 'A' && char <= 'Z' {
			char += 'a' - 'A'
		}
		lowered = append(lowered, char)
	}
	return string(bytes.TrimSpace(lowered))
}

// typedValueCorpus covers every branch the fast paths can take and the
// malformed, boundary and non-ASCII inputs that must still fall through to
// encoding/json.
func typedValueCorpus() []string {
	return []string{
		// Well-formed strings.
		`"plain"`, `""`, `"with space"`, `"  padded  "`, `"/api/v1/resource/3"`,
		`"tab\tescape"`, `"quote\"inside"`, `"backslash\\end"`, `"unicodeé"`,
		`"café"`, "\"café\"", `"emoji🎮"`, `"\u0000"`,
		// Strings that are malformed or carry raw control bytes.
		`"unterminated`, `unquoted`, `"interior"quote"`, "\"raw\nnewline\"",
		"\"raw\ttab\"", "\"invalid\xffutf8\"", `" "`, `"`,
		// Numbers accepted by the JSON grammar.
		`0`, `-0`, `1`, `-1`, `42`, `-42`, `3.5`, `-3.5`, `0.0`, `1e3`, `1E3`,
		`1e+3`, `1e-3`, `-2.5e-4`, `9007199254740993`, `123456789012345678901234567890`,
		`0.1`, `  7  `, `1.0`,
		// Numbers rejected by the JSON grammar but accepted by strconv.
		`NaN`, `Inf`, `-Inf`, `+1`, `.5`, `1.`, `01`, `-01`, `0x10`, `0x1p-2`,
		`1_000`, `1e`, `1e+`, `--1`, `1.2.3`, `1 2`, ``,
		// Booleans and look-alikes.
		`true`, `false`, `  true  `, `True`, `TRUE`, `"true"`, `1`, `0`,
		// Composites and null.
		`null`, `[]`, `[1,2,3]`, `[1,"two",3.5,true,null]`, `{"nested":1}`,
		`{"a":{"b":[1,2]}}`, `[`, `}`, `[1,`,
	}
}

func typedTypeCorpus() []string {
	return []string{
		"string", "String", "STRING", " string ",
		"integer", "int", "Integer", "INT",
		"double", "float", "Double", "FLOAT",
		"boolean", "bool", "Boolean",
		"array", "Array",
		"unknown", "", "object",
	}
}

func TestCoerceTypedValueMatchesReference(t *testing.T) {
	for _, attrType := range typedTypeCorpus() {
		for _, rawValue := range typedValueCorpus() {
			t.Run(fmt.Sprintf("%s/%q", attrType, rawValue), func(t *testing.T) {
				raw := json.RawMessage(rawValue)
				want := referenceCoerceTypedValue(attrType, json.RawMessage(rawValue))
				got := coerceTypedValue(attrType, raw)

				// NaN is never equal to itself, so it is compared by shape.
				if wantFloat, ok := want.(float64); ok && math.IsNaN(wantFloat) {
					gotFloat, ok := got.(float64)
					require.True(t, ok, "want NaN float64, got %T", got)
					require.True(t, math.IsNaN(gotFloat), "want NaN, got %v", gotFloat)
					return
				}
				require.IsType(t, want, got)
				require.Equal(t, want, got)
			})
		}
	}
}

// TestJSONNumberLiteralIsASoundShortcut checks the property coerceTypedValue
// relies on: whenever the literal scan accepts a payload, encoding/json accepts
// it too and yields exactly the same json.Number. The scan is deliberately
// narrower than encoding/json, which also takes quoted numbers, literals with
// trailing bytes and JSON null, so the converse is not required.
func TestJSONNumberLiteralIsASoundShortcut(t *testing.T) {
	accepted := 0
	for _, rawValue := range typedValueCorpus() {
		num, ok := jsonNumberLiteral(json.RawMessage(rawValue))
		if !ok {
			continue
		}
		accepted++

		var reference json.Number
		decoder := json.NewDecoder(bytes.NewReader([]byte(rawValue)))
		decoder.UseNumber()
		require.NoErrorf(t, decoder.Decode(&reference),
			"literal scan accepted %q but encoding/json rejects it", rawValue)
		require.Equalf(t, reference, num, "json.Number mismatch for %q", rawValue)
	}

	// The corpus must actually exercise the shortcut.
	require.Greater(t, accepted, 15)
}

// TestJSONNumberLiteralRejectsNonGrammarNumbers pins the inputs the shortcut
// must decline, so strconv's wider syntax can never be mistaken for JSON's.
func TestJSONNumberLiteralRejectsNonGrammarNumbers(t *testing.T) {
	for _, rawValue := range []string{
		`NaN`, `Inf`, `-Inf`, `+1`, `.5`, `1.`, `01`, `-01`, `0x10`, `0x1p-2`,
		`1_000`, `1e`, `1e+`, `--1`, `1.2.3`, `1 2`, ``, `null`, `true`, `"5"`,
		`12abc`, `1.9xyz`, `1e3x`, `1,2`, `-`,
	} {
		_, ok := jsonNumberLiteral(json.RawMessage(rawValue))
		require.Falsef(t, ok, "literal scan must decline %q", rawValue)
	}
}

// TestUnquoteASCIIJSONStringIsASoundShortcut checks the same property for the
// string shortcut: when it fires, encoding/json produces the same string.
func TestUnquoteASCIIJSONStringIsASoundShortcut(t *testing.T) {
	accepted := 0
	for _, rawValue := range typedValueCorpus() {
		str, ok := unquoteASCIIJSONString(json.RawMessage(rawValue))
		if !ok {
			continue
		}
		accepted++

		var reference string
		require.NoErrorf(t, json.Unmarshal([]byte(rawValue), &reference),
			"string scan accepted %q but encoding/json rejects it", rawValue)
		require.Equalf(t, reference, str, "string mismatch for %q", rawValue)
	}
	require.Greater(t, accepted, 3)
}

func TestUnquoteASCIIJSONStringDeclinesWhatItCannotResolve(t *testing.T) {
	for _, rawValue := range []string{
		`"tab\tescape"`, `"quote\"inside"`, `"backslash\\end"`, `"unicode\u00e9"`,
		"\"caf\u00e9\"", `"emoji🎮"`, `"unterminated`, `unquoted`,
		`"interior"quote"`, "\"raw\nnewline\"", "\"invalid\xffutf8\"", `"`,
		`42`, `true`, `null`, `[]`, `{}`, ``,
	} {
		_, ok := unquoteASCIIJSONString(json.RawMessage(rawValue))
		require.Falsef(t, ok, "string scan must decline %q", rawValue)
	}
}

func TestDecodeTypedAttributesReusesScratchWithoutAliasing(t *testing.T) {
	// Attributes of deliberately mixed shape, decoded through one scratch
	// envelope: a value that aliased the scratch buffer would be overwritten by
	// a later attribute and show up as a wrong value here.
	rawAttrs := map[string]json.RawMessage{
		"short":        json.RawMessage(`{"type":"string","value":"a"}`),
		"long":         json.RawMessage(`{"type":"string","value":"a much longer attribute value than the others"}`),
		"int":          json.RawMessage(`{"type":"integer","value":4321}`),
		"double":       json.RawMessage(`{"type":"double","value":2.5}`),
		"bool":         json.RawMessage(`{"type":"boolean","value":true}`),
		"array":        json.RawMessage(`{"type":"array","value":[1,"two",3.5]}`),
		"escaped":      json.RawMessage(`{"type":"string","value":"tab\there"}`),
		"unicode":      json.RawMessage(`{"type":"string","value":"café"}`),
		"typeless":     json.RawMessage(`{"value":"no type member"}`),
		"valueless":    json.RawMessage(`{"type":"string"}`),
		"plain string": json.RawMessage(`"not wrapped"`),
		"plain number": json.RawMessage(`17`),
		"plain object": json.RawMessage(`{"other":"members"}`),
		"unknown type": json.RawMessage(`{"type":"widget","value":9}`),
		"empty object": json.RawMessage(`{}`),
		// A null value member still reaches json.RawMessage.UnmarshalJSON as the
		// four bytes "null", so the wrapper is taken as typed and the string
		// decoder turns a JSON null into the zero string.
		"null value":    json.RawMessage(`{"type":"string","value":null}`),
		"nested object": json.RawMessage(`{"type":"object","value":{"a":1}}`),
	}

	want := map[string]any{
		"short":         "a",
		"long":          "a much longer attribute value than the others",
		"int":           int64(4321),
		"double":        2.5,
		"bool":          true,
		"array":         []any{int64(1), "two", 3.5},
		"escaped":       "tab\there",
		"unicode":       "café",
		"typeless":      map[string]any{"value": "no type member"},
		"valueless":     map[string]any{"type": "string"},
		"plain string":  "not wrapped",
		"plain number":  int64(17),
		"plain object":  map[string]any{"other": "members"},
		"unknown type":  int64(9),
		"empty object":  map[string]any{},
		"null value":    "",
		"nested object": map[string]any{"a": int64(1)},
	}

	// Repeated so the scratch is warm and its buffer is being reused.
	for range 5 {
		require.Equal(t, want, decodeTypedAttributes(rawAttrs))
	}
}

func TestDecodeTypedAttributesEmpty(t *testing.T) {
	require.Nil(t, decodeTypedAttributes(nil))
	require.Nil(t, decodeTypedAttributes(map[string]json.RawMessage{}))
}

// BenchmarkDecodeTypedAttributes covers a log record's attribute set in the
// shape an SDK sends: mostly short ASCII strings with a couple of numbers.
func BenchmarkDecodeTypedAttributes(b *testing.B) {
	rawAttrs := map[string]json.RawMessage{
		"service":          json.RawMessage(`{"type":"string","value":"gameserver"}`),
		"server_id":        json.RawMessage(`{"type":"string","value":"srv-017"}`),
		"environment":      json.RawMessage(`{"type":"string","value":"production"}`),
		"release":          json.RawMessage(`{"type":"string","value":"1.4.2"}`),
		"http.route":       json.RawMessage(`{"type":"string","value":"/api/v1/resource/3"}`),
		"http.status_code": json.RawMessage(`{"type":"integer","value":200}`),
		"duration_ms":      json.RawMessage(`{"type":"double","value":41.372}`),
		"user_id":          json.RawMessage(`{"type":"string","value":"user-28714"}`),
	}

	b.ReportAllocs()
	for range b.N {
		if got := decodeTypedAttributes(rawAttrs); len(got) != len(rawAttrs) {
			b.Fatalf("decoded %d attributes, want %d", len(got), len(rawAttrs))
		}
	}
}
