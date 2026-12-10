// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package logpredicate

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/cafecito-games/observe/server/internal/model"
)

const attributeFieldPrefix = "attr."

// promotedFieldOrder defines the canonical ordering for promoted log dimensions.
var promotedFieldOrder = map[string]int{
	"service":     0,
	"environment": 1,
	"server_id":   2,
	"release":     3,
	"trace_id":    4,
}

// PromotedFields returns the canonical ordered list of promoted log field names.
func PromotedFields() []string {
	return []string{"service", "environment", "server_id", "release", "trace_id"}
}

// FieldRef is a parsed, validated log predicate field reference.
type FieldRef struct {
	Canonical string
	Kind      model.LogPredicateFieldKind
	Key       string
}

// ParseField parses and validates a canonical field name, accepting promoted
// fields (service, server_id, environment, release, trace_id) and custom
// attributes under the attr.<key> namespace.
func ParseField(raw string) (FieldRef, error) {
	if raw == "" {
		return FieldRef{}, newValidationError("", "field must not be empty")
	}
	if !utf8.ValidString(raw) {
		return FieldRef{}, newValidationError("", "field must be valid UTF-8")
	}
	if strings.TrimSpace(raw) != raw {
		return FieldRef{}, newValidationError(raw, "leading or trailing whitespace is not allowed")
	}
	for _, r := range raw {
		if unicode.IsControl(r) {
			return FieldRef{}, newValidationError(raw, "control characters are not allowed")
		}
	}

	if _, isPromoted := promotedFieldOrder[raw]; isPromoted {
		return FieldRef{
			Canonical: raw,
			Kind:      model.LogPredicateFieldPromoted,
			Key:       raw,
		}, nil
	}

	if attrKey, isAttr := strings.CutPrefix(raw, attributeFieldPrefix); isAttr {
		if err := ValidateAttributeKey(attrKey); err != nil {
			return FieldRef{}, err
		}
		return FieldRef{
			Canonical: raw,
			Kind:      model.LogPredicateFieldAttribute,
			Key:       attrKey,
		}, nil
	}

	return FieldRef{}, newValidationError(
		raw,
		"unknown field; expected one of service, server_id, environment, release, trace_id, or attr.<key>",
	)
}

// ValidateAttributeKey validates the bare <key> portion of an attribute filter
// (used by attr=key=value, model.LogQuery.Attributes, and attr.<key>).
func ValidateAttributeKey(key string) error {
	if key == "" {
		return newValidationError(attributeFieldPrefix, "attribute key must not be empty")
	}
	if len(key) > MaxKeyLength {
		return newValidationError(attributeFieldPrefix+key, "attribute key exceeds maximum length of %d bytes", MaxKeyLength)
	}
	if !utf8.ValidString(key) {
		return newValidationError("", "attribute key must be valid UTF-8")
	}
	if strings.TrimSpace(key) != key {
		return newValidationError(attributeFieldPrefix+key, "leading or trailing whitespace is not allowed in attribute key")
	}
	if strings.ContainsRune(key, '=') {
		return newValidationError(attributeFieldPrefix+key, "'=' is not allowed in attribute key")
	}
	for _, r := range key {
		if unicode.IsControl(r) {
			return newValidationError(attributeFieldPrefix+key, "control characters are not allowed in attribute key")
		}
	}
	return nil
}

// SQLPrefilterKind classifies a conservative SQL prefilter derived from a compiled predicate.
type SQLPrefilterKind string

const (
	// SQLPrefilterNone indicates no SQL prefilter applies; the predicate must be evaluated in Go.
	SQLPrefilterNone SQLPrefilterKind = "none"
	// SQLPrefilterExact filters with col = Value.
	SQLPrefilterExact SQLPrefilterKind = "exact"
	// SQLPrefilterNotExact filters with col != Value.
	SQLPrefilterNotExact SQLPrefilterKind = "not_exact"
	// SQLPrefilterPrefixRange filters with col >= Prefix (and col < UpperBound when UpperBound is non-empty).
	SQLPrefilterPrefixRange SQLPrefilterKind = "prefix_range"
	// SQLPrefilterNonEmpty filters with col != ''.
	SQLPrefilterNonEmpty SQLPrefilterKind = "non_empty"
)

// SQLPrefilter describes a conservative SQL prefilter on a promoted log column.
// Every record accepted by the authoritative Go matcher is guaranteed to be
// accepted by the SQL prefilter.
type SQLPrefilter struct {
	Kind       SQLPrefilterKind
	Value      string
	Prefix     string
	UpperBound string
}

// Matches evaluates the SQL prefilter semantics against a promoted column value
// using binary UTF-8 string comparison matching SQLite's default BINARY collation.
func (p SQLPrefilter) Matches(value string) bool {
	switch p.Kind {
	case SQLPrefilterNone:
		return true
	case SQLPrefilterExact:
		return value == p.Value
	case SQLPrefilterNotExact:
		return value != p.Value
	case SQLPrefilterPrefixRange:
		if value < p.Prefix {
			return false
		}
		if p.UpperBound != "" && value >= p.UpperBound {
			return false
		}
		return true
	case SQLPrefilterNonEmpty:
		return value != ""
	default:
		return true
	}
}

// CompiledPredicate is an immutable, validated, compiled log filter predicate.
type CompiledPredicate struct {
	predicate    model.LogPredicate
	attributeKey string
	glob         *Glob
	sqlPrefilter SQLPrefilter
}

// Predicate returns the canonical model.LogPredicate value.
func (p CompiledPredicate) Predicate() model.LogPredicate {
	return p.predicate
}

// Field returns the canonical field name (promoted column name or attr.<key>).
func (p CompiledPredicate) Field() string {
	return p.predicate.Field
}

// Kind returns whether the predicate targets a promoted column or structured attribute.
func (p CompiledPredicate) Kind() model.LogPredicateFieldKind {
	return p.predicate.Kind
}

// AttributeKey returns the bare attribute key when Kind is LogPredicateFieldAttribute,
// or empty string for promoted fields.
func (p CompiledPredicate) AttributeKey() string {
	return p.attributeKey
}

// Operator returns the predicate operator.
func (p CompiledPredicate) Operator() model.LogPredicateOperator {
	return p.predicate.Operator
}

// Glob returns the compiled glob for match/not_match predicates, or nil for exists.
func (p CompiledPredicate) Glob() *Glob {
	return p.glob
}

// SQLPrefilter returns a conservative SQL prefilter for promoted columns.
// Attribute predicates always return SQLPrefilterNone.
func (p CompiledPredicate) SQLPrefilter() SQLPrefilter {
	return p.sqlPrefilter
}

// MatchPromotedValue evaluates a promoted-field predicate against a column string value.
func (p CompiledPredicate) MatchPromotedValue(value string) bool {
	switch p.predicate.Operator {
	case model.LogPredicateOperatorMatch:
		return p.glob.Match(value)
	case model.LogPredicateOperatorNotMatch:
		return !p.glob.Match(value)
	case model.LogPredicateOperatorExists:
		return value != ""
	default:
		return false
	}
}

// MatchAttributes evaluates an attribute predicate against a log record's attributes map.
func (p CompiledPredicate) MatchAttributes(attrs map[string]any) bool {
	rawVal, present := attrs[p.attributeKey]
	if !present || rawVal == nil {
		return p.predicate.Operator == model.LogPredicateOperatorNotMatch
	}
	stringVal := StringifyAttributeValue(rawVal)
	switch p.predicate.Operator {
	case model.LogPredicateOperatorMatch:
		return p.glob.Match(stringVal)
	case model.LogPredicateOperatorNotMatch:
		return !p.glob.Match(stringVal)
	case model.LogPredicateOperatorExists:
		return stringVal != ""
	default:
		return false
	}
}

// MatchRecord evaluates the compiled predicate against a model.LogRecord.
func (p CompiledPredicate) MatchRecord(record model.LogRecord) bool {
	if p.predicate.Kind == model.LogPredicateFieldAttribute {
		return p.MatchAttributes(record.Attributes)
	}
	return p.MatchPromotedValue(promotedValue(record, p.predicate.Field))
}

// CompiledSet is an immutable, deterministically ordered set of compiled log predicates.
// It is safe for concurrent read evaluation across goroutines.
type CompiledSet struct {
	predicates []CompiledPredicate
}

// Len returns the number of predicates in the set.
func (s *CompiledSet) Len() int {
	if s == nil {
		return 0
	}
	return len(s.predicates)
}

// IsEmpty reports whether the set contains no predicates.
func (s *CompiledSet) IsEmpty() bool {
	return s.Len() == 0
}

// Predicates returns a freshly allocated copy of the normalized, sorted model.LogPredicate slice.
func (s *CompiledSet) Predicates() []model.LogPredicate {
	if s == nil || len(s.predicates) == 0 {
		return nil
	}
	out := make([]model.LogPredicate, len(s.predicates))
	for index, compiled := range s.predicates {
		out[index] = compiled.predicate
	}
	return out
}

// Compiled returns a freshly allocated copy of the compiled predicates in canonical order.
func (s *CompiledSet) Compiled() []CompiledPredicate {
	if s == nil || len(s.predicates) == 0 {
		return nil
	}
	out := make([]CompiledPredicate, len(s.predicates))
	copy(out, s.predicates)
	return out
}

// MatchRecord reports whether record satisfies every predicate in the set (AND semantics).
// A nil or empty CompiledSet matches every record.
func (s *CompiledSet) MatchRecord(record model.LogRecord) bool {
	if s == nil {
		return true
	}
	for index := range s.predicates {
		if !s.predicates[index].MatchRecord(record) {
			return false
		}
	}
	return true
}

// Compile validates, deduplicates, compiles, and deterministically sorts canonical
// model.LogPredicate values into an immutable CompiledSet.
func Compile(predicates []model.LogPredicate) (*CompiledSet, error) {
	if len(predicates) == 0 {
		return &CompiledSet{}, nil
	}
	if len(predicates) > MaxPredicateCount {
		return nil, newValidationError("", "query exceeds maximum predicate count of %d", MaxPredicateCount)
	}

	compiled := make([]CompiledPredicate, 0, len(predicates))
	seenFields := make(map[string]struct{}, len(predicates))

	for _, rawPred := range predicates {
		fieldRef, err := ParseField(rawPred.Field)
		if err != nil {
			return nil, err
		}
		if rawPred.Kind != "" && rawPred.Kind != fieldRef.Kind {
			return nil, newValidationError(
				fieldRef.Canonical,
				"field kind %q does not match field %q (expected %q)",
				rawPred.Kind, fieldRef.Canonical, fieldRef.Kind,
			)
		}
		if _, duplicate := seenFields[fieldRef.Canonical]; duplicate {
			return nil, newValidationError(fieldRef.Canonical, "duplicate or conflicting predicate for field")
		}
		seenFields[fieldRef.Canonical] = struct{}{}

		canonical := model.LogPredicate{
			Field:    fieldRef.Canonical,
			Kind:     fieldRef.Kind,
			Operator: rawPred.Operator,
			Value:    rawPred.Value,
		}

		var compiledGlob *Glob
		switch rawPred.Operator {
		case model.LogPredicateOperatorMatch, model.LogPredicateOperatorNotMatch:
			if rawPred.Value == "" {
				return nil, newValidationError(fieldRef.Canonical, "operator %q requires a non-empty value", rawPred.Operator)
			}
			compiledGlob, err = CompileGlob(rawPred.Value)
			if err != nil {
				return nil, wrapFieldError(fieldRef.Canonical, err)
			}
		case model.LogPredicateOperatorExists:
			if rawPred.Value != "" {
				return nil, newValidationError(fieldRef.Canonical, "operator %q must not include a value", rawPred.Operator)
			}
		default:
			return nil, newValidationError(fieldRef.Canonical, "unsupported operator %q", rawPred.Operator)
		}

		attrKey := ""
		if fieldRef.Kind == model.LogPredicateFieldAttribute {
			attrKey = fieldRef.Key
		}

		compiled = append(compiled, CompiledPredicate{
			predicate:    canonical,
			attributeKey: attrKey,
			glob:         compiledGlob,
			sqlPrefilter: buildSQLPrefilter(fieldRef.Kind, canonical.Operator, compiledGlob),
		})
	}

	slices.SortFunc(compiled, compareCompiledPredicates)
	return &CompiledSet{predicates: compiled}, nil
}

// CompileLogQuery normalizes legacy scalar/map fields and canonical Predicates on
// model.LogQuery into an immutable CompiledSet. A field may appear at most once
// across legacy fields and Predicates; duplicates or conflicts fail closed.
func CompileLogQuery(query model.LogQuery) (*CompiledSet, error) {
	predicates := make([]model.LogPredicate, 0, len(query.Predicates)+len(query.Attributes)+5)

	if query.Service != "" {
		predicates = append(predicates, model.LogPredicate{
			Field:    "service",
			Kind:     model.LogPredicateFieldPromoted,
			Operator: model.LogPredicateOperatorMatch,
			Value:    query.Service,
		})
	}
	if query.Environment != "" {
		predicates = append(predicates, model.LogPredicate{
			Field:    "environment",
			Kind:     model.LogPredicateFieldPromoted,
			Operator: model.LogPredicateOperatorMatch,
			Value:    query.Environment,
		})
	}
	if query.ServerID != "" {
		predicates = append(predicates, model.LogPredicate{
			Field:    "server_id",
			Kind:     model.LogPredicateFieldPromoted,
			Operator: model.LogPredicateOperatorMatch,
			Value:    query.ServerID,
		})
	}
	if query.Release != "" {
		predicates = append(predicates, model.LogPredicate{
			Field:    "release",
			Kind:     model.LogPredicateFieldPromoted,
			Operator: model.LogPredicateOperatorMatch,
			Value:    query.Release,
		})
	}
	if query.TraceID != "" {
		predicates = append(predicates, model.LogPredicate{
			Field:    "trace_id",
			Kind:     model.LogPredicateFieldPromoted,
			Operator: model.LogPredicateOperatorMatch,
			Value:    query.TraceID,
		})
	}

	if len(query.Attributes) > 0 {
		for _, key := range slices.Sorted(maps.Keys(query.Attributes)) {
			if err := ValidateAttributeKey(key); err != nil {
				return nil, err
			}
			predicates = append(predicates, model.LogPredicate{
				Field:    attributeFieldPrefix + key,
				Kind:     model.LogPredicateFieldAttribute,
				Operator: model.LogPredicateOperatorMatch,
				Value:    query.Attributes[key],
			})
		}
	}

	predicates = append(predicates, query.Predicates...)
	return Compile(predicates)
}

// ParseURLValues parses and normalizes URL query parameters into an immutable CompiledSet.
// Supported parameters:
//   - Positive promoted dimensions: service, server_id, env / environment (with conflict rejection), release, trace_id
//   - Positive custom attributes: repeated attr=key=value
//   - Negated predicates: repeated not=field=value
//   - Existence predicates: repeated exists=field
//
// Legacy top-level attr.<key>=value parameters are rejected fail-closed.
func ParseURLValues(values url.Values) (*CompiledSet, error) {
	if len(values) == 0 {
		return &CompiledSet{}, nil
	}

	var legacyAttrParams []string
	for key := range values {
		if strings.HasPrefix(key, attributeFieldPrefix) {
			legacyAttrParams = append(legacyAttrParams, key)
		}
	}
	if len(legacyAttrParams) > 0 {
		slices.Sort(legacyAttrParams)
		return nil, newValidationError(
			legacyAttrParams[0],
			"unsupported legacy attribute parameter %q; use attr=key=value",
			legacyAttrParams[0],
		)
	}

	var predicates []model.LogPredicate

	for _, field := range []string{"service", "server_id", "release", "trace_id"} {
		val, set, err := singleOptionalParam(values, field)
		if err != nil {
			return nil, err
		}
		if set {
			predicates = append(predicates, model.LogPredicate{
				Field:    field,
				Kind:     model.LogPredicateFieldPromoted,
				Operator: model.LogPredicateOperatorMatch,
				Value:    val,
			})
		}
	}

	envVal, envSet, err := singleOptionalParam(values, "env")
	if err != nil {
		return nil, err
	}
	environmentVal, environmentSet, err := singleOptionalParam(values, "environment")
	if err != nil {
		return nil, err
	}
	if envSet && environmentSet && envVal != environmentVal {
		return nil, newValidationError(
			"environment",
			"conflicting 'env' and 'environment' parameters: %q and %q",
			envVal, environmentVal,
		)
	}
	if envSet {
		predicates = append(predicates, model.LogPredicate{
			Field:    "environment",
			Kind:     model.LogPredicateFieldPromoted,
			Operator: model.LogPredicateOperatorMatch,
			Value:    envVal,
		})
	} else if environmentSet {
		predicates = append(predicates, model.LogPredicate{
			Field:    "environment",
			Kind:     model.LogPredicateFieldPromoted,
			Operator: model.LogPredicateOperatorMatch,
			Value:    environmentVal,
		})
	}

	for _, raw := range values["attr"] {
		attrKey, attrVal, found := strings.Cut(raw, "=")
		if !found {
			return nil, newValidationError("attr", "invalid 'attr' filter %q; expected key=value", raw)
		}
		if err := ValidateAttributeKey(attrKey); err != nil {
			return nil, err
		}
		if attrVal == "" {
			return nil, newValidationError(attributeFieldPrefix+attrKey, "invalid 'attr' filter %q; value must not be empty", raw)
		}
		predicates = append(predicates, model.LogPredicate{
			Field:    attributeFieldPrefix + attrKey,
			Kind:     model.LogPredicateFieldAttribute,
			Operator: model.LogPredicateOperatorMatch,
			Value:    attrVal,
		})
	}

	for _, raw := range values["not"] {
		rawField, pattern, found := strings.Cut(raw, "=")
		if !found {
			return nil, newValidationError("not", "invalid 'not' filter %q; expected field=value", raw)
		}
		fieldRef, fieldErr := ParseField(rawField)
		if fieldErr != nil {
			return nil, fieldErr
		}
		if pattern == "" {
			return nil, newValidationError(fieldRef.Canonical, "invalid 'not' filter %q; value must not be empty", raw)
		}
		predicates = append(predicates, model.LogPredicate{
			Field:    fieldRef.Canonical,
			Kind:     fieldRef.Kind,
			Operator: model.LogPredicateOperatorNotMatch,
			Value:    pattern,
		})
	}

	for _, raw := range values["exists"] {
		fieldRef, fieldErr := ParseField(raw)
		if fieldErr != nil {
			return nil, fieldErr
		}
		predicates = append(predicates, model.LogPredicate{
			Field:    fieldRef.Canonical,
			Kind:     fieldRef.Kind,
			Operator: model.LogPredicateOperatorExists,
		})
	}

	return Compile(predicates)
}

// StringifyAttributeValue converts a structured log attribute value to its canonical
// string representation, preserving existing storage and query stringification semantics.
func StringifyAttributeValue(val any) string {
	if val == nil {
		return ""
	}
	switch typed := val.(type) {
	case string:
		return typed
	case bool:
		return strconv.FormatBool(typed)
	case int:
		return strconv.Itoa(typed)
	case int64:
		return strconv.FormatInt(typed, 10)
	case float64:
		return strconv.FormatFloat(typed, 'f', -1, 64)
	case json.Number:
		return typed.String()
	default:
		encoded, err := json.Marshal(typed)
		if err != nil {
			return fmt.Sprint(typed)
		}
		return string(encoded)
	}
}

func singleOptionalParam(values url.Values, name string) (string, bool, error) {
	rawList, exists := values[name]
	if !exists {
		return "", false, nil
	}
	if len(rawList) > 1 {
		return "", false, newValidationError(name, "duplicate '%s' query parameter is not allowed", name)
	}
	if len(rawList) == 0 || rawList[0] == "" {
		return "", false, newValidationError(name, "query parameter '%s' must not be empty", name)
	}
	return rawList[0], true, nil
}

func buildSQLPrefilter(kind model.LogPredicateFieldKind, op model.LogPredicateOperator, glob *Glob) SQLPrefilter {
	if kind != model.LogPredicateFieldPromoted {
		return SQLPrefilter{Kind: SQLPrefilterNone}
	}

	switch op {
	case model.LogPredicateOperatorExists:
		return SQLPrefilter{Kind: SQLPrefilterNonEmpty}
	case model.LogPredicateOperatorMatch:
		if exact, ok := glob.ExactValue(); ok {
			return SQLPrefilter{Kind: SQLPrefilterExact, Value: exact}
		}
		if prefix, ok := glob.LiteralPrefix(); ok {
			upperBound, _ := glob.PrefixUpperBound()
			return SQLPrefilter{
				Kind:       SQLPrefilterPrefixRange,
				Prefix:     prefix,
				UpperBound: upperBound,
			}
		}
		return SQLPrefilter{Kind: SQLPrefilterNone}
	case model.LogPredicateOperatorNotMatch:
		if exact, ok := glob.ExactValue(); ok {
			return SQLPrefilter{Kind: SQLPrefilterNotExact, Value: exact}
		}
		return SQLPrefilter{Kind: SQLPrefilterNone}
	default:
		return SQLPrefilter{Kind: SQLPrefilterNone}
	}
}

func compareCompiledPredicates(left, right CompiledPredicate) int {
	leftPromoted := left.predicate.Kind == model.LogPredicateFieldPromoted
	rightPromoted := right.predicate.Kind == model.LogPredicateFieldPromoted
	if leftPromoted != rightPromoted {
		if leftPromoted {
			return -1
		}
		return 1
	}
	if leftPromoted {
		return cmp.Compare(promotedFieldOrder[left.predicate.Field], promotedFieldOrder[right.predicate.Field])
	}
	return cmp.Compare(left.predicate.Field, right.predicate.Field)
}

func promotedValue(record model.LogRecord, field string) string {
	switch field {
	case "service":
		return record.Service
	case "environment":
		return record.Environment
	case "server_id":
		return record.ServerID
	case "release":
		return record.Release
	case "trace_id":
		return record.TraceID
	default:
		return ""
	}
}

func wrapFieldError(field string, err error) error {
	if err == nil {
		return nil
	}
	var validationErr *ValidationError
	if errors.As(err, &validationErr) && validationErr.Field == "" {
		return &ValidationError{
			Field:   field,
			Message: validationErr.Message,
		}
	}
	return err
}
