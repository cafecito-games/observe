// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package dashboard

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
)

// Document is the untyped JSON object representation of a dashboard document
// passed through schema migration steps before decoding into Dashboard.
type Document map[string]any

// MigrationFunc transforms a dashboard document from schema version N to N+1.
type MigrationFunc func(previous Document) (Document, error)

// MigrationRegistry holds an ordered chain of single-step schema migrations
// from version 1 up to latestVersion.
type MigrationRegistry struct {
	latestVersion int
	steps         map[int]MigrationFunc
}

var defaultMigrations = mustNewMigrationRegistry(LatestVersion, nil)

func mustNewMigrationRegistry(latestVersion int, steps map[int]MigrationFunc) *MigrationRegistry {
	registry, err := NewMigrationRegistry(latestVersion, steps)
	if err != nil {
		panic(err)
	}
	return registry
}

// DefaultMigrationRegistry returns the server's built-in migration registry.
func DefaultMigrationRegistry() *MigrationRegistry {
	return defaultMigrations
}

// NewMigrationRegistry constructs a validated migration registry covering
// every single-step transition from version 1 to latestVersion.
func NewMigrationRegistry(latestVersion int, steps map[int]MigrationFunc) (*MigrationRegistry, error) {
	if latestVersion < 1 {
		return nil, fmt.Errorf("latestVersion must be at least 1, got %d", latestVersion)
	}
	copied := make(map[int]MigrationFunc, len(steps))
	for fromVersion, step := range steps {
		if fromVersion < 1 || fromVersion >= latestVersion {
			return nil, fmt.Errorf("migration step from version %d is out of range for latest version %d", fromVersion, latestVersion)
		}
		if step == nil {
			return nil, fmt.Errorf("migration step from version %d must not be nil", fromVersion)
		}
		copied[fromVersion] = step
	}
	for version := 1; version < latestVersion; version++ {
		if _, exists := copied[version]; !exists {
			return nil, fmt.Errorf("missing migration step from version %d to %d", version, version+1)
		}
	}
	return &MigrationRegistry{
		latestVersion: latestVersion,
		steps:         copied,
	}, nil
}

// LatestVersion returns the highest schema version supported by the registry.
func (r *MigrationRegistry) LatestVersion() int {
	return r.latestVersion
}

// Migrate advances doc through every registered migration step from its
// declared version to r.LatestVersion(). It does not mutate the caller's map.
func (r *MigrationRegistry) Migrate(doc Document) (Document, error) {
	if doc == nil {
		return nil, errors.New("dashboard document is nil")
	}

	version, err := extractDocumentVersion(doc)
	if err != nil {
		return nil, err
	}
	if version > r.latestVersion {
		return nil, &UnsupportedVersionError{
			Version:    version,
			MaxVersion: r.latestVersion,
		}
	}

	current := cloneDocument(doc)
	for currentVersion := version; currentVersion < r.latestVersion; currentVersion++ {
		step, exists := r.steps[currentVersion]
		if !exists || step == nil {
			return nil, fmt.Errorf("missing migration step from version %d to %d", currentVersion, currentVersion+1)
		}
		next, stepErr := step(current)
		if stepErr != nil {
			return nil, fmt.Errorf("migrate dashboard from version %d to %d: %w", currentVersion, currentVersion+1, stepErr)
		}
		if next == nil {
			return nil, fmt.Errorf("migrate dashboard from version %d to %d: step returned nil document", currentVersion, currentVersion+1)
		}
		expectedVersion := currentVersion + 1
		if _, hasVersion := next["version"]; !hasVersion {
			next["version"] = expectedVersion
		} else {
			nextVersion, versionErr := extractDocumentVersion(next)
			if versionErr != nil {
				return nil, fmt.Errorf("migrate dashboard from version %d to %d: %w", currentVersion, expectedVersion, versionErr)
			}
			switch nextVersion {
			case currentVersion:
				next["version"] = expectedVersion
			case expectedVersion:
			default:
				return nil, fmt.Errorf("migrate dashboard from version %d to %d: step produced unexpected version %d", currentVersion, expectedVersion, nextVersion)
			}
		}
		current = next
	}
	return current, nil
}

// DecodeMigrateAndValidate decodes a JSON dashboard document, runs the
// migration chain before validation, decodes strictly into Dashboard
// (rejecting unknown fields), and runs fail-closed validation.
func (r *MigrationRegistry) DecodeMigrateAndValidate(raw []byte) (Dashboard, error) {
	doc, err := DecodeDocument(raw)
	if err != nil {
		return Dashboard{}, err
	}

	migrated, err := r.Migrate(doc)
	if err != nil {
		return Dashboard{}, err
	}

	encoded, err := json.Marshal(migrated)
	if err != nil {
		return Dashboard{}, fmt.Errorf("marshal migrated dashboard document: %w", err)
	}

	var board Dashboard
	decoder := json.NewDecoder(bytes.NewReader(encoded))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&board); err != nil {
		return Dashboard{}, fmt.Errorf("decode migrated dashboard document: %w", err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return Dashboard{}, errors.New("decode migrated dashboard document: unexpected trailing data")
	}

	if err := board.validateWithMaxVersion(r.latestVersion); err != nil {
		return Dashboard{}, err
	}
	return board, nil
}

// Validate checks board fail-closed against this registry's latest supported
// version, rather than the package-wide LatestVersion, so a caller holding a
// registry validates against the same ceiling it migrates to.
func (r *MigrationRegistry) Validate(board Dashboard) error {
	return board.validateWithMaxVersion(r.latestVersion)
}

// Migrate runs the default server migration chain over doc.
func Migrate(doc Document) (Document, error) {
	return defaultMigrations.Migrate(doc)
}

// DecodeMigrateAndValidate decodes, migrates through the default migration
// chain, and validates a JSON dashboard document.
func DecodeMigrateAndValidate(raw []byte) (Dashboard, error) {
	return defaultMigrations.DecodeMigrateAndValidate(raw)
}

// DecodeDocument parses raw JSON into the untyped document representation,
// decoding numbers as json.Number so a caller can inspect a document's version
// without a float round trip. It rejects anything that is not a single JSON
// object.
func DecodeDocument(raw []byte) (Document, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil, errors.New("dashboard JSON document is empty")
	}
	if trimmed[0] != '{' {
		return nil, errors.New("dashboard JSON document must be an object")
	}

	var doc Document
	decoder := json.NewDecoder(bytes.NewReader(trimmed))
	decoder.UseNumber()
	if err := decoder.Decode(&doc); err != nil {
		return nil, fmt.Errorf("decode dashboard JSON: %w", err)
	}
	if doc == nil {
		return nil, errors.New("dashboard JSON document must be an object")
	}

	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		if err != nil {
			return nil, fmt.Errorf("decode dashboard JSON: %w", err)
		}
		return nil, errors.New("decode dashboard JSON: unexpected trailing data")
	}
	return doc, nil
}

func extractDocumentVersion(doc Document) (int, error) {
	rawVersion, exists := doc["version"]
	if !exists || rawVersion == nil {
		return 0, errors.New("dashboard version is required and must be a positive integer")
	}

	var version int
	switch typed := rawVersion.(type) {
	case int:
		version = typed
	case int32:
		version = int(typed)
	case int64:
		if typed > math.MaxInt || typed < math.MinInt {
			return 0, fmt.Errorf("dashboard version %d is out of range", typed)
		}
		version = int(typed)
	case json.Number:
		text := typed.String()
		if strings.ContainsAny(text, ".eE") {
			return 0, fmt.Errorf("dashboard version %q must be a positive integer", text)
		}
		parsed, err := strconv.Atoi(text)
		if err != nil {
			return 0, fmt.Errorf("dashboard version %q must be a positive integer", text)
		}
		version = parsed
	case float64:
		if math.IsNaN(typed) || math.IsInf(typed, 0) || math.Trunc(typed) != typed || typed > float64(math.MaxInt) || typed < float64(math.MinInt) {
			return 0, fmt.Errorf("dashboard version %v must be a positive integer", typed)
		}
		version = int(typed)
	default:
		return 0, fmt.Errorf("dashboard version must be a positive integer, got %T", rawVersion)
	}

	if version < 1 {
		return 0, fmt.Errorf("dashboard version must be a positive integer, got %d", version)
	}
	return version, nil
}

func cloneDocument(doc Document) Document {
	if doc == nil {
		return nil
	}
	cloned := make(Document, len(doc))
	for key, value := range doc {
		cloned[key] = cloneAny(value)
	}
	return cloned
}

func cloneAny(value any) any {
	switch typed := value.(type) {
	case Document:
		return cloneDocument(typed)
	case map[string]any:
		cloned := make(map[string]any, len(typed))
		for key, item := range typed {
			cloned[key] = cloneAny(item)
		}
		return cloned
	case []any:
		cloned := make([]any, len(typed))
		for index, item := range typed {
			cloned[index] = cloneAny(item)
		}
		return cloned
	case map[string]string:
		return maps.Clone(typed)
	case []string:
		return slices.Clone(typed)
	case []int:
		return slices.Clone(typed)
	case []Document:
		cloned := make([]Document, len(typed))
		for index, item := range typed {
			cloned[index] = cloneDocument(item)
		}
		return cloned
	case []map[string]any:
		cloned := make([]map[string]any, len(typed))
		for index, item := range typed {
			if item == nil {
				continue
			}
			copied := make(map[string]any, len(item))
			for key, element := range item {
				copied[key] = cloneAny(element)
			}
			cloned[index] = copied
		}
		return cloned
	default:
		return value
	}
}
