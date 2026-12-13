// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package dashboardspec

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/cafecito-games/observe/sdk/go/dashboard"
)

// ErrNoDashboardFiles is returned by LoadPath when a directory contains no *.yaml files.
var ErrNoDashboardFiles = errors.New("no *.yaml dashboard files found")

var (
	yamlLinePattern         = regexp.MustCompile(`line (\d+)`)
	yamlColumnPattern       = regexp.MustCompile(`column (\d+)`)
	yamlTypeErrorLinePrefix = regexp.MustCompile(`^line (\d+):\s*(.+)$`)
	yamlUnknownFieldPattern = regexp.MustCompile(`^field ([^ ]+) not found\b`)
)

// ParseError describes a YAML syntax, structure, or decode failure with file,
// 1-based line, and 1-based column information.
type ParseError struct {
	File    string `json:"file,omitempty"`
	Line    int    `json:"line"`
	Column  int    `json:"column"`
	Message string `json:"message"`
}

// Error formats the parse error naming file, line, and column.
func (e ParseError) Error() string {
	line := max(e.Line, 1)
	column := max(e.Column, 1)
	if e.File != "" {
		return fmt.Sprintf("%s: line %d, column %d: %s", e.File, line, column, e.Message)
	}
	return fmt.Sprintf("line %d, column %d: %s", line, column, e.Message)
}

// ParseErrors collects one or more YAML parse or decode failures.
type ParseErrors []ParseError

// Error joins all parse error messages separated by newlines.
func (e ParseErrors) Error() string {
	lines := make([]string, len(e))
	for index, item := range e {
		lines[index] = item.Error()
	}
	return strings.Join(lines, "\n")
}

// Unwrap exposes each individual ParseError to errors.Is and errors.As.
func (e ParseErrors) Unwrap() []error {
	errs := make([]error, len(e))
	for index, item := range e {
		errs[index] = item
	}
	return errs
}

// LoadedDashboard represents a single validated dashboard loaded from disk
// together with its compiled JSON document.
type LoadedDashboard struct {
	File      string
	Dashboard dashboard.Dashboard
	JSON      []byte
}

// ParseYAMLUnvalidated decodes a single YAML dashboard document strictly
// (rejecting syntax errors, unknown fields, duplicate keys, non-mapping roots,
// and multiple YAML documents) without running semantic validation.
func ParseYAMLUnvalidated(file string, data []byte) (dashboard.Dashboard, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return dashboard.Dashboard{}, ParseErrors{{
			File:    file,
			Line:    1,
			Column:  1,
			Message: "dashboard YAML document is empty",
		}}
	}

	var rootNode yaml.Node
	nodeDecoder := yaml.NewDecoder(bytes.NewReader(data))
	if err := nodeDecoder.Decode(&rootNode); err != nil {
		if errors.Is(err, io.EOF) {
			return dashboard.Dashboard{}, ParseErrors{{
				File:    file,
				Line:    1,
				Column:  1,
				Message: "dashboard YAML document is empty",
			}}
		}
		line, column, msg := parseYAMLErrorLocation(err, data, nil)
		return dashboard.Dashboard{}, ParseErrors{{
			File:    file,
			Line:    line,
			Column:  column,
			Message: msg,
		}}
	}

	var trailing yaml.Node
	if err := nodeDecoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		if err != nil {
			line, column, msg := parseYAMLErrorLocation(err, data, nil)
			return dashboard.Dashboard{}, ParseErrors{{
				File:    file,
				Line:    line,
				Column:  column,
				Message: msg,
			}}
		}
		line, column := nodePosition(&trailing, data)
		return dashboard.Dashboard{}, ParseErrors{{
			File:    file,
			Line:    line,
			Column:  column,
			Message: "multiple YAML documents are not supported",
		}}
	}

	if rootNode.Kind != yaml.DocumentNode || len(rootNode.Content) == 0 || rootNode.Content[0].Tag == "!!null" {
		line, column := nodePosition(&rootNode, data)
		return dashboard.Dashboard{}, ParseErrors{{
			File:    file,
			Line:    line,
			Column:  column,
			Message: "dashboard YAML document is empty",
		}}
	}

	rootMapping := rootNode.Content[0]
	if rootMapping.Kind != yaml.MappingNode {
		line, column := nodePosition(rootMapping, data)
		return dashboard.Dashboard{}, ParseErrors{{
			File:    file,
			Line:    line,
			Column:  column,
			Message: "dashboard YAML document must be a mapping",
		}}
	}

	if dupErrs := findDuplicateMappingKeys(file, rootMapping); len(dupErrs) > 0 {
		return dashboard.Dashboard{}, dupErrs
	}

	if nullEnumErrs := findExplicitNullWidgetEnumFields(file, rootMapping); len(nullEnumErrs) > 0 {
		return dashboard.Dashboard{}, nullEnumErrs
	}

	if strictFieldErrs := findExplicitNullWidgetFields(file, rootMapping); len(strictFieldErrs) > 0 {
		return dashboard.Dashboard{}, strictFieldErrs
	}

	if nullPieErrs := findNullWidgetPieFields(file, rootMapping); len(nullPieErrs) > 0 {
		return dashboard.Dashboard{}, nullPieErrs
	}

	if invalidBarDimErrs := findInvalidWidgetBarDimensionFields(file, rootMapping); len(invalidBarDimErrs) > 0 {
		return dashboard.Dashboard{}, invalidBarDimErrs
	}

	if nullDiagramErrs := findNullWidgetDiagramFields(file, rootMapping); len(nullDiagramErrs) > 0 {
		return dashboard.Dashboard{}, nullDiagramErrs
	}

	if nullStateMapErrs := findNullWidgetStateMapFields(file, rootMapping); len(nullStateMapErrs) > 0 {
		return dashboard.Dashboard{}, nullStateMapErrs
	}

	if invalidStatusGridErrs := findInvalidWidgetStatusGridFields(file, rootMapping); len(invalidStatusGridErrs) > 0 {
		return dashboard.Dashboard{}, invalidStatusGridErrs
	}

	if nullTableErrs := findNullTableAndLimitFields(file, rootMapping); len(nullTableErrs) > 0 {
		return dashboard.Dashboard{}, nullTableErrs
	}

	if invalidAnnotationErrs := findInvalidWidgetAnnotationFields(file, rootMapping); len(invalidAnnotationErrs) > 0 {
		return dashboard.Dashboard{}, invalidAnnotationErrs
	}

	if invalidTreemapErrs := findInvalidWidgetTreemapFields(file, rootMapping); len(invalidTreemapErrs) > 0 {
		return dashboard.Dashboard{}, invalidTreemapErrs
	}

	if invalidScatterErrs := findInvalidWidgetScatterFields(file, rootMapping); len(invalidScatterErrs) > 0 {
		return dashboard.Dashboard{}, invalidScatterErrs
	}

	if invalidCalendarHeatmapErrs := findInvalidWidgetCalendarHeatmapFields(file, rootMapping); len(invalidCalendarHeatmapErrs) > 0 {
		return dashboard.Dashboard{}, invalidCalendarHeatmapErrs
	}

	if invalidFunnelErrs := findInvalidWidgetFunnelFields(file, rootMapping); len(invalidFunnelErrs) > 0 {
		return dashboard.Dashboard{}, invalidFunnelErrs
	}

	if invalidGeoMapErrs := findInvalidWidgetGeoMapFields(file, rootMapping); len(invalidGeoMapErrs) > 0 {
		return dashboard.Dashboard{}, invalidGeoMapErrs
	}

	var board dashboard.Dashboard
	structDecoder := yaml.NewDecoder(bytes.NewReader(data))
	structDecoder.KnownFields(true)
	if err := structDecoder.Decode(&board); err != nil {
		var typeErr *yaml.TypeError
		if errors.As(err, &typeErr) && len(typeErr.Errors) > 0 {
			parseErrs := make(ParseErrors, 0, len(typeErr.Errors))
			for _, entry := range typeErr.Errors {
				line, column, msg := parseTypeErrorEntry(entry, data, rootMapping)
				parseErrs = append(parseErrs, ParseError{
					File:    file,
					Line:    line,
					Column:  column,
					Message: msg,
				})
			}
			return dashboard.Dashboard{}, parseErrs
		}
		line, column, msg := parseYAMLErrorLocation(err, data, rootMapping)
		return dashboard.Dashboard{}, ParseErrors{{
			File:    file,
			Line:    line,
			Column:  column,
			Message: msg,
		}}
	}

	return board, nil
}

// validateFile runs the shared fail-closed document validation and attaches
// file to every finding, so a message names the file to fix. The rules
// themselves live in sdk/go/dashboard, which the server validates with too:
// a board this accepts is a board the server accepts, for the same reasons.
func validateFile(board dashboard.Dashboard, file string) error {
	err := board.Validate()
	if err == nil {
		return nil
	}
	var findings dashboard.ValidationErrors
	if errors.As(err, &findings) {
		return findings.WithFile(file)
	}
	return err
}

// ParseYAML decodes and fail-closed validates a single YAML dashboard document.
func ParseYAML(file string, data []byte) (dashboard.Dashboard, error) {
	board, err := ParseYAMLUnvalidated(file, data)
	if err != nil {
		return dashboard.Dashboard{}, err
	}
	if err := validateFile(board, file); err != nil {
		return dashboard.Dashboard{}, err
	}
	return board, nil
}

// ParseFile reads path from disk and parses and validates it as a dashboard YAML document.
func ParseFile(path string) (dashboard.Dashboard, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return dashboard.Dashboard{}, fmt.Errorf("read %s: %w", path, err)
	}
	return ParseYAML(path, data)
}

// LoadPath loads, validates, and compiles either a single YAML file or every
// *.yaml file in a directory (sorted lexicographically). It fails closed on
// missing paths, directories containing no *.yaml files, YAML parse errors,
// validation errors, and duplicate dashboard names across files.
func LoadPath(path string) ([]LoadedDashboard, error) {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" {
		return nil, errors.New("dashboard path must not be empty")
	}

	info, err := os.Stat(trimmed)
	if err != nil {
		return nil, fmt.Errorf("stat %s: %w", trimmed, err)
	}

	var files []string
	if !info.IsDir() {
		files = []string{trimmed}
	} else {
		entries, readErr := os.ReadDir(trimmed)
		if readErr != nil {
			return nil, fmt.Errorf("read directory %s: %w", trimmed, readErr)
		}
		for _, entry := range entries {
			if !strings.HasSuffix(entry.Name(), ".yaml") {
				continue
			}
			fullPath := filepath.Join(trimmed, entry.Name())
			entryInfo, statErr := os.Stat(fullPath)
			if statErr != nil {
				return nil, fmt.Errorf("stat %s: %w", fullPath, statErr)
			}
			if entryInfo.IsDir() {
				continue
			}
			files = append(files, fullPath)
		}
		slices.Sort(files)
		if len(files) == 0 {
			return nil, fmt.Errorf("directory %q: %w", trimmed, ErrNoDashboardFiles)
		}
	}

	loaded := make([]LoadedDashboard, 0, len(files))
	seenNames := make(map[string]string, len(files))
	var allErrs []error

	for _, filePath := range files {
		data, readErr := os.ReadFile(filePath)
		if readErr != nil {
			allErrs = append(allErrs, fmt.Errorf("read %s: %w", filePath, readErr))
			continue
		}

		board, parseErr := ParseYAMLUnvalidated(filePath, data)
		if parseErr != nil {
			allErrs = append(allErrs, parseErr)
			continue
		}

		fileHasErr := false
		if validateErr := validateFile(board, filePath); validateErr != nil {
			allErrs = append(allErrs, validateErr)
			fileHasErr = true
		}

		if board.Dashboard != "" {
			if firstFile, dup := seenNames[board.Dashboard]; dup {
				allErrs = append(allErrs, dashboard.ValidationErrors{{
					File:    filePath,
					Field:   "dashboard",
					Message: fmt.Sprintf("duplicate dashboard name %q (also declared in %s)", board.Dashboard, firstFile),
				}})
				fileHasErr = true
			} else {
				seenNames[board.Dashboard] = filePath
			}
		}

		if fileHasErr {
			continue
		}

		compiled, compileErr := CompileJSON(board)
		if compileErr != nil {
			allErrs = append(allErrs, fmt.Errorf("%s: compile json: %w", filePath, compileErr))
			continue
		}

		loaded = append(loaded, LoadedDashboard{
			File:      filePath,
			Dashboard: board,
			JSON:      compiled,
		})
	}

	if len(allErrs) > 0 {
		return nil, errors.Join(allErrs...)
	}
	return loaded, nil
}

// CompileJSON encodes board to deterministic compact JSON matching the Observe
// Query API wire contract without HTML-escaping operators such as > or <.
func CompileJSON(board dashboard.Dashboard) ([]byte, error) {
	var buf bytes.Buffer
	encoder := json.NewEncoder(&buf)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(board); err != nil {
		return nil, fmt.Errorf("encode dashboard json: %w", err)
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

// CompileJSONIndent encodes board to deterministic 2-space indented JSON
// without HTML-escaping operators such as > or <.
func CompileJSONIndent(board dashboard.Dashboard) ([]byte, error) {
	var buf bytes.Buffer
	encoder := json.NewEncoder(&buf)
	encoder.SetIndent("", "  ")
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(board); err != nil {
		return nil, fmt.Errorf("encode dashboard json: %w", err)
	}
	return buf.Bytes(), nil
}

// MarshalYAML renders board as a canonical 2-space indented YAML projection.
// The output is deterministic and re-parses to an identical Dashboard document,
// but is a projection rather than a byte-for-byte round-trip of hand-authored YAML.
func MarshalYAML(board dashboard.Dashboard) ([]byte, error) {
	var buf bytes.Buffer
	encoder := yaml.NewEncoder(&buf)
	encoder.SetIndent(2)
	if err := encoder.Encode(board); err != nil {
		_ = encoder.Close()
		return nil, fmt.Errorf("encode dashboard yaml: %w", err)
	}
	if err := encoder.Close(); err != nil {
		return nil, fmt.Errorf("close dashboard yaml encoder: %w", err)
	}
	return buf.Bytes(), nil
}

// ProjectJSONToYAML decodes a stored JSON dashboard document and projects it
// to canonical YAML.
func ProjectJSONToYAML(rawJSON []byte) ([]byte, error) {
	trimmed := bytes.TrimSpace(rawJSON)
	if len(trimmed) == 0 {
		return nil, errors.New("dashboard JSON document is empty")
	}
	var board dashboard.Dashboard
	decoder := json.NewDecoder(bytes.NewReader(trimmed))
	if err := decoder.Decode(&board); err != nil {
		return nil, fmt.Errorf("decode dashboard json: %w", err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return nil, errors.New("decode dashboard json: unexpected trailing data")
	}
	return MarshalYAML(board)
}

func findDuplicateMappingKeys(file string, node *yaml.Node) ParseErrors {
	if node == nil {
		return nil
	}
	var errs ParseErrors
	var walk func(current *yaml.Node)
	walk = func(current *yaml.Node) {
		if current == nil {
			return
		}
		if current.Kind == yaml.MappingNode {
			seen := make(map[string]*yaml.Node, len(current.Content)/2)
			for index := 0; index+1 < len(current.Content); index += 2 {
				keyNode := current.Content[index]
				valueNode := current.Content[index+1]
				if keyNode.Kind == yaml.ScalarNode {
					if first, dup := seen[keyNode.Value]; dup {
						errs = append(errs, ParseError{
							File:    file,
							Line:    max(keyNode.Line, 1),
							Column:  max(keyNode.Column, 1),
							Message: fmt.Sprintf("duplicate key %q (already defined at line %d, column %d)", keyNode.Value, max(first.Line, 1), max(first.Column, 1)),
						})
					} else {
						seen[keyNode.Value] = keyNode
					}
				}
				walk(valueNode)
			}
			return
		}
		for _, child := range current.Content {
			walk(child)
		}
	}
	walk(node)
	return errs
}

type explicitNullWidgetEnumRule struct {
	key     string
	message string
}

var explicitNullWidgetEnumRules = []explicitNullWidgetEnumRule{
	{
		key:     "style",
		message: `unsupported meter style null (must be "linear" or "radial")`,
	},
	{
		key:     "orientation",
		message: `unsupported orientation null (must be "horizontal" or "vertical")`,
	},
	{
		key:     "bar_mode",
		message: `unsupported bar_mode null (must be "ranked", "grouped", "stacked", or "stacked_percent")`,
	},
}

func findExplicitNullWidgetEnumFields(file string, rootMapping *yaml.Node) ParseErrors {
	sectionsNode := mappingValue(rootMapping, "sections")
	if sectionsNode == nil || sectionsNode.Kind != yaml.SequenceNode {
		return nil
	}
	var errs ParseErrors
	for _, sectionNode := range sectionsNode.Content {
		rowsNode := mappingValue(resolveYAMLAlias(sectionNode), "rows")
		if rowsNode == nil || rowsNode.Kind != yaml.SequenceNode {
			continue
		}
		for _, rowNode := range rowsNode.Content {
			widgetsNode := mappingValue(resolveYAMLAlias(rowNode), "widgets")
			if widgetsNode == nil || widgetsNode.Kind != yaml.SequenceNode {
				continue
			}
			for _, widgetNode := range widgetsNode.Content {
				resolvedWidget := resolveYAMLAlias(widgetNode)
				for _, rule := range explicitNullWidgetEnumRules {
					keyNode, valueNode := mappingEntry(resolvedWidget, rule.key)
					if keyNode == nil || valueNode == nil {
						continue
					}
					resolvedValue := resolveYAMLAlias(valueNode)
					if resolvedValue != nil && resolvedValue.Kind == yaml.ScalarNode && resolvedValue.ShortTag() == "!!null" {
						errs = append(errs, ParseError{
							File:    file,
							Line:    max(keyNode.Line, 1),
							Column:  max(keyNode.Column, 1),
							Message: rule.message,
						})
					}
				}
			}
		}
	}
	return errs
}

type strictWidgetFieldRule struct {
	key             string
	nullMessage     string
	emptyMessage    string
	rejectEmptyText bool
}

var strictWidgetFieldRules = []strictWidgetFieldRule{
	{
		key:         "stack_mode",
		nullMessage: `stack_mode must be a string ("absolute" or "percent"), not null`,
	},
	{
		key:         "compare",
		nullMessage: `compare must be a string ("previous_window" or a positive duration such as "24h" or "168h"), not null`,
	},
	{
		key:         "compare_display",
		nullMessage: `unsupported compare_display null (must be "both", "absolute", or "relative")`,
	},
	{
		key:         "trend_polarity",
		nullMessage: `unsupported trend_polarity null (must be "higher_is_better" or "lower_is_better")`,
	},
	{
		key:             "compare_offset",
		nullMessage:     `invalid duration null for compare_offset (must be a positive duration string)`,
		emptyMessage:    `invalid duration "" for compare_offset (must be a positive duration string)`,
		rejectEmptyText: true,
	},
	{
		key:         "target",
		nullMessage: `target must be a positive number, not null`,
	},
}

func findExplicitNullWidgetFields(file string, rootMapping *yaml.Node) ParseErrors {
	_, sectionsNode, hasSections := resolveMappingEntry(rootMapping, "sections", make(map[*yaml.Node]bool))
	if !hasSections || sectionsNode == nil || sectionsNode.Kind != yaml.SequenceNode {
		return nil
	}
	var errs ParseErrors
	for _, sectionNode := range sectionsNode.Content {
		sectionMapping := resolveYAMLAlias(sectionNode)
		sectionID := ""
		if _, idNode, hasID := resolveMappingEntry(sectionMapping, "id", make(map[*yaml.Node]bool)); hasID && idNode != nil && idNode.Kind == yaml.ScalarNode {
			sectionID = idNode.Value
		}
		_, rowsNode, hasRows := resolveMappingEntry(sectionMapping, "rows", make(map[*yaml.Node]bool))
		if !hasRows || rowsNode == nil || rowsNode.Kind != yaml.SequenceNode {
			continue
		}
		for rowIndex, rowNode := range rowsNode.Content {
			_, widgetsNode, hasWidgets := resolveMappingEntry(resolveYAMLAlias(rowNode), "widgets", make(map[*yaml.Node]bool))
			if !hasWidgets || widgetsNode == nil || widgetsNode.Kind != yaml.SequenceNode {
				continue
			}
			for widgetIndex, widgetNode := range widgetsNode.Content {
				widgetMapping := resolveYAMLAlias(widgetNode)
				if widgetMapping == nil || widgetMapping.Kind != yaml.MappingNode {
					continue
				}
				for _, rule := range strictWidgetFieldRules {
					keyNode, resolvedValue, found := resolveMappingEntry(widgetMapping, rule.key, make(map[*yaml.Node]bool))
					if !found || keyNode == nil || resolvedValue == nil || resolvedValue.Kind != yaml.ScalarNode {
						continue
					}
					if resolvedValue.ShortTag() == "!!null" {
						errs = append(errs, ParseError{
							File:    file,
							Line:    max(keyNode.Line, 1),
							Column:  max(keyNode.Column, 1),
							Message: rule.nullMessage,
						})
					} else if rule.rejectEmptyText && resolvedValue.Value == "" {
						errs = append(errs, ParseError{
							File:    file,
							Line:    max(keyNode.Line, 1),
							Column:  max(keyNode.Column, 1),
							Message: rule.emptyMessage,
						})
					}
				}
				histKeyNode, histValueNode, hasHistogramMode := resolveMappingEntry(widgetMapping, "histogram_mode", make(map[*yaml.Node]bool))
				if hasHistogramMode && histValueNode != nil && histValueNode.Kind == yaml.ScalarNode && histValueNode.Tag == "!!null" {
					message := fmt.Sprintf(
						`section %q row %d widget %d (histogram_mode): histogram_mode must be a string ("bars" or "cdf"), not null`,
						sectionID, rowIndex, widgetIndex,
					)
					errs = append(errs, ParseError{
						File:    file,
						Line:    max(histKeyNode.Line, 1),
						Column:  max(histKeyNode.Column, 1),
						Message: message,
					})
				}
			}
		}
	}
	return errs
}

func findNullWidgetPieFields(file string, rootMapping *yaml.Node) ParseErrors {
	_, sectionsNode, found := resolveMappingEntry(rootMapping, "sections", make(map[*yaml.Node]bool))
	if !found || sectionsNode == nil || sectionsNode.Kind != yaml.SequenceNode {
		return nil
	}

	pieFields := []struct {
		key     string
		message string
	}{
		{key: "pie_style", message: "pie_style must be a non-empty string, not null"},
		{key: "pie_labels", message: "pie_labels must be a non-empty string, not null"},
		{key: "show_total", message: "show_total must be a boolean, not null"},
	}

	var errs ParseErrors
	for _, sectionNode := range sectionsNode.Content {
		_, rowsNode, hasRows := resolveMappingEntry(resolveYAMLAlias(sectionNode), "rows", make(map[*yaml.Node]bool))
		if !hasRows || rowsNode == nil || rowsNode.Kind != yaml.SequenceNode {
			continue
		}
		for _, rowNode := range rowsNode.Content {
			_, widgetsNode, hasWidgets := resolveMappingEntry(resolveYAMLAlias(rowNode), "widgets", make(map[*yaml.Node]bool))
			if !hasWidgets || widgetsNode == nil || widgetsNode.Kind != yaml.SequenceNode {
				continue
			}
			for _, widgetNode := range widgetsNode.Content {
				widgetMapping := resolveYAMLAlias(widgetNode)
				if widgetMapping == nil || widgetMapping.Kind != yaml.MappingNode {
					continue
				}
				for _, field := range pieFields {
					keyNode, valueNode, exists := resolveMappingEntry(widgetMapping, field.key, make(map[*yaml.Node]bool))
					if exists && valueNode != nil && valueNode.Kind == yaml.ScalarNode && valueNode.ShortTag() == "!!null" {
						errs = append(errs, ParseError{
							File:    file,
							Line:    max(valueNode.Line, max(keyNode.Line, 1)),
							Column:  max(valueNode.Column, max(keyNode.Column, 1)),
							Message: field.message,
						})
					}
				}
			}
		}
	}
	return errs
}

func findInvalidWidgetBarDimensionFields(file string, rootMapping *yaml.Node) ParseErrors {
	_, sectionsNode, found := resolveMappingEntry(rootMapping, "sections", make(map[*yaml.Node]bool))
	if !found || sectionsNode == nil || sectionsNode.Kind != yaml.SequenceNode {
		return nil
	}

	barDimensionFields := []string{"category_by", "series_by"}

	var errs ParseErrors
	for _, sectionNode := range sectionsNode.Content {
		_, rowsNode, hasRows := resolveMappingEntry(resolveYAMLAlias(sectionNode), "rows", make(map[*yaml.Node]bool))
		if !hasRows || rowsNode == nil || rowsNode.Kind != yaml.SequenceNode {
			continue
		}
		for _, rowNode := range rowsNode.Content {
			_, widgetsNode, hasWidgets := resolveMappingEntry(resolveYAMLAlias(rowNode), "widgets", make(map[*yaml.Node]bool))
			if !hasWidgets || widgetsNode == nil || widgetsNode.Kind != yaml.SequenceNode {
				continue
			}
			for _, widgetNode := range widgetsNode.Content {
				widgetMapping := resolveYAMLAlias(widgetNode)
				if widgetMapping == nil || widgetMapping.Kind != yaml.MappingNode {
					continue
				}
				for _, field := range barDimensionFields {
					keyNode, valueNode, exists := resolveMappingEntry(widgetMapping, field, make(map[*yaml.Node]bool))
					if !exists || valueNode == nil || valueNode.Kind != yaml.ScalarNode {
						continue
					}
					if valueNode.ShortTag() == "!!null" {
						errs = append(errs, ParseError{
							File:    file,
							Line:    max(valueNode.Line, max(keyNode.Line, 1)),
							Column:  max(valueNode.Column, max(keyNode.Column, 1)),
							Message: fmt.Sprintf("%s must be a non-empty string, not null", field),
						})
						continue
					}
					if valueNode.ShortTag() == "!!str" && strings.TrimSpace(valueNode.Value) == "" {
						errs = append(errs, ParseError{
							File:    file,
							Line:    max(valueNode.Line, max(keyNode.Line, 1)),
							Column:  max(valueNode.Column, max(keyNode.Column, 1)),
							Message: fmt.Sprintf("%s must not be empty", field),
						})
					}
				}
			}
		}
	}
	return errs
}

func findNullWidgetDiagramFields(file string, rootMapping *yaml.Node) ParseErrors {
	_, sectionsNode, found := resolveMappingEntry(rootMapping, "sections", make(map[*yaml.Node]bool))
	if !found || sectionsNode == nil || sectionsNode.Kind != yaml.SequenceNode {
		return nil
	}

	strictBindingFields := []string{"target", "query", "formula", "agg", "agg_order"}
	var errs ParseErrors
	for _, sectionNode := range sectionsNode.Content {
		_, rowsNode, hasRows := resolveMappingEntry(resolveYAMLAlias(sectionNode), "rows", make(map[*yaml.Node]bool))
		if !hasRows || rowsNode == nil || rowsNode.Kind != yaml.SequenceNode {
			continue
		}
		for _, rowNode := range rowsNode.Content {
			_, widgetsNode, hasWidgets := resolveMappingEntry(resolveYAMLAlias(rowNode), "widgets", make(map[*yaml.Node]bool))
			if !hasWidgets || widgetsNode == nil || widgetsNode.Kind != yaml.SequenceNode {
				continue
			}
			for _, widgetNode := range widgetsNode.Content {
				widgetMapping := resolveYAMLAlias(widgetNode)
				if widgetMapping == nil || widgetMapping.Kind != yaml.MappingNode {
					continue
				}
				if keyNode, valueNode, exists := resolveMappingEntry(widgetMapping, "mermaid", make(map[*yaml.Node]bool)); exists && valueNode != nil && valueNode.Kind == yaml.ScalarNode && valueNode.ShortTag() == "!!null" {
					errs = append(errs, ParseError{
						File:    file,
						Line:    max(valueNode.Line, max(keyNode.Line, 1)),
						Column:  max(valueNode.Column, max(keyNode.Column, 1)),
						Message: "mermaid must be a string, not null",
					})
				}
				keyNode, bindingsNode, hasBindings := resolveMappingEntry(widgetMapping, "bindings", make(map[*yaml.Node]bool))
				if !hasBindings || bindingsNode == nil {
					continue
				}
				if bindingsNode.Kind == yaml.ScalarNode && bindingsNode.ShortTag() == "!!null" {
					errs = append(errs, ParseError{
						File:    file,
						Line:    max(bindingsNode.Line, max(keyNode.Line, 1)),
						Column:  max(bindingsNode.Column, max(keyNode.Column, 1)),
						Message: "bindings must be a sequence, not null",
					})
					continue
				}
				if bindingsNode.Kind != yaml.SequenceNode {
					continue
				}
				for _, bindingNode := range bindingsNode.Content {
					resolvedBinding := resolveYAMLAlias(bindingNode)
					if resolvedBinding == nil {
						continue
					}
					if resolvedBinding.Kind == yaml.ScalarNode && resolvedBinding.ShortTag() == "!!null" {
						errs = append(errs, ParseError{
							File:    file,
							Line:    max(resolvedBinding.Line, 1),
							Column:  max(resolvedBinding.Column, 1),
							Message: "diagram binding must be a mapping, not null",
						})
						continue
					}
					if resolvedBinding.Kind != yaml.MappingNode {
						continue
					}
					for _, fieldKey := range strictBindingFields {
						fKey, fVal, exists := resolveMappingEntry(resolvedBinding, fieldKey, make(map[*yaml.Node]bool))
						if !exists || fVal == nil || fVal.Kind != yaml.ScalarNode {
							continue
						}
						if fVal.ShortTag() == "!!null" {
							errs = append(errs, ParseError{
								File:    file,
								Line:    max(fVal.Line, max(fKey.Line, 1)),
								Column:  max(fVal.Column, max(fKey.Column, 1)),
								Message: fieldKey + " must be a non-empty string, not null",
							})
						} else if fVal.ShortTag() == "!!str" && strings.TrimSpace(fVal.Value) == "" {
							errs = append(errs, ParseError{
								File:    file,
								Line:    max(fVal.Line, max(fKey.Line, 1)),
								Column:  max(fVal.Column, max(fKey.Column, 1)),
								Message: fieldKey + " must be a non-empty string",
							})
						}
					}
				}
			}
		}
	}
	return errs
}

func findNullWidgetStateMapFields(file string, rootMapping *yaml.Node) ParseErrors {
	_, sectionsNode, found := resolveMappingEntry(rootMapping, "sections", make(map[*yaml.Node]bool))
	if !found || sectionsNode == nil || sectionsNode.Kind != yaml.SequenceNode {
		return nil
	}

	entryFields := []struct {
		key     string
		message string
	}{
		{key: "label", message: "state_map label must be a string, not null"},
		{key: "tone", message: "state_map tone must be a non-empty string, not null"},
		{key: "value", message: "state_map value must be a finite number, not null"},
		{key: "min", message: "state_map min must be a finite number, not null"},
		{key: "max", message: "state_map max must be a finite number, not null"},
	}

	var errs ParseErrors
	for _, sectionNode := range sectionsNode.Content {
		_, rowsNode, hasRows := resolveMappingEntry(resolveYAMLAlias(sectionNode), "rows", make(map[*yaml.Node]bool))
		if !hasRows || rowsNode == nil || rowsNode.Kind != yaml.SequenceNode {
			continue
		}
		for _, rowNode := range rowsNode.Content {
			_, widgetsNode, hasWidgets := resolveMappingEntry(resolveYAMLAlias(rowNode), "widgets", make(map[*yaml.Node]bool))
			if !hasWidgets || widgetsNode == nil || widgetsNode.Kind != yaml.SequenceNode {
				continue
			}
			for _, widgetNode := range widgetsNode.Content {
				widgetMapping := resolveYAMLAlias(widgetNode)
				if widgetMapping == nil || widgetMapping.Kind != yaml.MappingNode {
					continue
				}
				stateMapKeyNode, stateMapValueNode, hasStateMap := resolveMappingEntry(widgetMapping, "state_map", make(map[*yaml.Node]bool))
				if !hasStateMap || stateMapValueNode == nil {
					continue
				}
				if stateMapValueNode.Kind == yaml.ScalarNode && stateMapValueNode.ShortTag() == "!!null" {
					errs = append(errs, ParseError{
						File:    file,
						Line:    max(stateMapValueNode.Line, max(stateMapKeyNode.Line, 1)),
						Column:  max(stateMapValueNode.Column, max(stateMapKeyNode.Column, 1)),
						Message: "state_map must be a list, not null",
					})
					continue
				}
				if stateMapValueNode.Kind != yaml.SequenceNode {
					continue
				}
				for _, elementNode := range stateMapValueNode.Content {
					resolvedElement := resolveYAMLAlias(elementNode)
					if resolvedElement == nil {
						continue
					}
					if resolvedElement.Kind == yaml.ScalarNode && resolvedElement.ShortTag() == "!!null" {
						errs = append(errs, ParseError{
							File:    file,
							Line:    max(resolvedElement.Line, 1),
							Column:  max(resolvedElement.Column, 1),
							Message: "state_map entry must be a mapping, not null",
						})
						continue
					}
					if resolvedElement.Kind != yaml.MappingNode {
						continue
					}
					for _, field := range entryFields {
						keyNode, valueNode, exists := resolveMappingEntry(resolvedElement, field.key, make(map[*yaml.Node]bool))
						if exists && valueNode != nil && valueNode.Kind == yaml.ScalarNode && valueNode.ShortTag() == "!!null" {
							errs = append(errs, ParseError{
								File:    file,
								Line:    max(valueNode.Line, max(keyNode.Line, 1)),
								Column:  max(valueNode.Column, max(keyNode.Column, 1)),
								Message: field.message,
							})
						}
					}
				}
			}
		}
	}
	return errs
}

func findInvalidWidgetStatusGridFields(file string, rootMapping *yaml.Node) ParseErrors {
	_, sectionsNode, found := resolveMappingEntry(rootMapping, "sections", make(map[*yaml.Node]bool))
	if !found || sectionsNode == nil || sectionsNode.Kind != yaml.SequenceNode {
		return nil
	}

	var errs ParseErrors
	for sectionIndex, sectionNode := range sectionsNode.Content {
		sectionMapping := resolveYAMLAlias(sectionNode)
		if sectionMapping == nil || sectionMapping.Kind != yaml.MappingNode {
			continue
		}
		sectionID := fmt.Sprintf("#%d", sectionIndex)
		if _, idNode, hasID := resolveMappingEntry(sectionMapping, "id", make(map[*yaml.Node]bool)); hasID && idNode != nil && idNode.Kind == yaml.ScalarNode && strings.TrimSpace(idNode.Value) != "" {
			sectionID = idNode.Value
		}

		_, rowsNode, hasRows := resolveMappingEntry(sectionMapping, "rows", make(map[*yaml.Node]bool))
		if !hasRows || rowsNode == nil || rowsNode.Kind != yaml.SequenceNode {
			continue
		}
		for rowIndex, rowNode := range rowsNode.Content {
			_, widgetsNode, hasWidgets := resolveMappingEntry(resolveYAMLAlias(rowNode), "widgets", make(map[*yaml.Node]bool))
			if !hasWidgets || widgetsNode == nil || widgetsNode.Kind != yaml.SequenceNode {
				continue
			}
			for widgetIndex, widgetNode := range widgetsNode.Content {
				widgetMapping := resolveYAMLAlias(widgetNode)
				if widgetMapping == nil || widgetMapping.Kind != yaml.MappingNode {
					continue
				}
				pathPrefix := fmt.Sprintf("section %q row %d widget %d", sectionID, rowIndex, widgetIndex)

				if keyNode, valueNode, exists := resolveMappingEntry(widgetMapping, "freshness", make(map[*yaml.Node]bool)); exists && valueNode != nil && valueNode.Kind == yaml.ScalarNode {
					switch {
					case valueNode.ShortTag() == "!!null":
						errs = append(errs, ParseError{
							File:    file,
							Line:    max(valueNode.Line, max(keyNode.Line, 1)),
							Column:  max(valueNode.Column, max(keyNode.Column, 1)),
							Message: pathPrefix + " (freshness): freshness must be a non-empty duration string, not null",
						})
					case strings.TrimSpace(valueNode.Value) == "":
						errs = append(errs, ParseError{
							File:    file,
							Line:    max(valueNode.Line, max(keyNode.Line, 1)),
							Column:  max(valueNode.Column, max(keyNode.Column, 1)),
							Message: pathPrefix + " (freshness): freshness must not be empty",
						})
					}
				}

				if keyNode, valueNode, exists := resolveMappingEntry(widgetMapping, "status_sort", make(map[*yaml.Node]bool)); exists && valueNode != nil && valueNode.Kind == yaml.ScalarNode {
					switch {
					case valueNode.ShortTag() == "!!null":
						errs = append(errs, ParseError{
							File:    file,
							Line:    max(valueNode.Line, max(keyNode.Line, 1)),
							Column:  max(valueNode.Column, max(keyNode.Column, 1)),
							Message: pathPrefix + " (status_sort): status_sort must be a non-empty string, not null",
						})
					case strings.TrimSpace(valueNode.Value) == "":
						errs = append(errs, ParseError{
							File:    file,
							Line:    max(valueNode.Line, max(keyNode.Line, 1)),
							Column:  max(valueNode.Column, max(keyNode.Column, 1)),
							Message: pathPrefix + " (status_sort): status_sort must not be empty",
						})
					}
				}

				if keyNode, valueNode, exists := resolveMappingEntry(widgetMapping, "tile_values", make(map[*yaml.Node]bool)); exists && valueNode != nil && valueNode.Kind == yaml.ScalarNode && valueNode.ShortTag() == "!!null" {
					errs = append(errs, ParseError{
						File:    file,
						Line:    max(valueNode.Line, max(keyNode.Line, 1)),
						Column:  max(valueNode.Column, max(keyNode.Column, 1)),
						Message: pathPrefix + " (tile_values): tile_values must be a boolean, not null",
					})
				}
			}
		}
	}
	return errs
}

func findNullTableAndLimitFields(file string, rootMapping *yaml.Node) ParseErrors {
	_, sectionsNode, found := resolveMappingEntry(rootMapping, "sections", make(map[*yaml.Node]bool))
	if !found || sectionsNode == nil || sectionsNode.Kind != yaml.SequenceNode {
		return nil
	}

	nullWidgetFields := []struct {
		key     string
		message string
	}{
		{key: "columns", message: "columns must be an array, not null"},
		{key: "sort", message: "sort must be an object, not null"},
		{key: "limit", message: "limit must be an integer, not null"},
	}

	var errs ParseErrors
	for _, sectionNode := range sectionsNode.Content {
		_, rowsNode, hasRows := resolveMappingEntry(resolveYAMLAlias(sectionNode), "rows", make(map[*yaml.Node]bool))
		if !hasRows || rowsNode == nil || rowsNode.Kind != yaml.SequenceNode {
			continue
		}
		for _, rowNode := range rowsNode.Content {
			_, widgetsNode, hasWidgets := resolveMappingEntry(resolveYAMLAlias(rowNode), "widgets", make(map[*yaml.Node]bool))
			if !hasWidgets || widgetsNode == nil || widgetsNode.Kind != yaml.SequenceNode {
				continue
			}
			for _, widgetNode := range widgetsNode.Content {
				widgetMapping := resolveYAMLAlias(widgetNode)
				if widgetMapping == nil || widgetMapping.Kind != yaml.MappingNode {
					continue
				}
				for _, field := range nullWidgetFields {
					keyNode, valueNode, exists := resolveMappingEntry(widgetMapping, field.key, make(map[*yaml.Node]bool))
					if !exists || valueNode == nil || valueNode.Kind != yaml.ScalarNode {
						continue
					}
					if valueNode.ShortTag() == "!!null" {
						errs = append(errs, ParseError{
							File:    file,
							Line:    max(valueNode.Line, max(keyNode.Line, 1)),
							Column:  max(valueNode.Column, max(keyNode.Column, 1)),
							Message: field.message,
						})
					} else if field.key == "limit" && valueNode.ShortTag() == "!!float" {
						errs = append(errs, ParseError{
							File:    file,
							Line:    max(valueNode.Line, max(keyNode.Line, 1)),
							Column:  max(valueNode.Column, max(keyNode.Column, 1)),
							Message: "limit must be an integer, not a floating-point number",
						})
					}
				}
				_, sortNode, hasSort := resolveMappingEntry(widgetMapping, "sort", make(map[*yaml.Node]bool))
				if !hasSort || sortNode == nil || sortNode.Kind != yaml.MappingNode {
					continue
				}
				keyNode, valueNode, hasDirection := resolveMappingEntry(sortNode, "direction", make(map[*yaml.Node]bool))
				if hasDirection && valueNode != nil && valueNode.Kind == yaml.ScalarNode && (valueNode.Tag == "!!null" || valueNode.ShortTag() == "!!null") {
					errs = append(errs, ParseError{
						File:    file,
						Line:    max(keyNode.Line, 1),
						Column:  max(keyNode.Column, 1),
						Message: `sort.direction must be a string ("asc" or "desc"), not null`,
					})
				}
			}
		}
	}
	return errs
}

func findInvalidWidgetAnnotationFields(file string, rootMapping *yaml.Node) ParseErrors {
	_, sectionsNode, found := resolveMappingEntry(rootMapping, "sections", make(map[*yaml.Node]bool))
	if !found || sectionsNode == nil || sectionsNode.Kind != yaml.SequenceNode {
		return nil
	}

	var errs ParseErrors
	for sectionIndex, sectionNode := range sectionsNode.Content {
		_, rowsNode, hasRows := resolveMappingEntry(resolveYAMLAlias(sectionNode), "rows", make(map[*yaml.Node]bool))
		if !hasRows || rowsNode == nil || rowsNode.Kind != yaml.SequenceNode {
			continue
		}
		for rowIndex, rowNode := range rowsNode.Content {
			_, widgetsNode, hasWidgets := resolveMappingEntry(resolveYAMLAlias(rowNode), "widgets", make(map[*yaml.Node]bool))
			if !hasWidgets || widgetsNode == nil || widgetsNode.Kind != yaml.SequenceNode {
				continue
			}
			for widgetIndex, widgetNode := range widgetsNode.Content {
				widgetMapping := resolveYAMLAlias(widgetNode)
				if widgetMapping == nil || widgetMapping.Kind != yaml.MappingNode {
					continue
				}
				annotationsKeyNode, annotationsNode, hasAnnotations := resolveMappingEntry(widgetMapping, "annotations", make(map[*yaml.Node]bool))
				if !hasAnnotations {
					continue
				}
				if annotationsNode != nil && annotationsNode.Kind == yaml.ScalarNode && annotationsNode.ShortTag() == "!!null" {
					line, column := annotationNodePosition(annotationsKeyNode, annotationsNode)
					errs = append(errs, ParseError{
						File:    file,
						Line:    line,
						Column:  column,
						Message: fmt.Sprintf("sections[%d].rows[%d].widgets[%d].annotations must be a list, not null", sectionIndex, rowIndex, widgetIndex),
					})
					continue
				}
				if annotationsNode == nil || annotationsNode.Kind != yaml.SequenceNode {
					continue
				}
				for annotationIndex, annotationNode := range annotationsNode.Content {
					annotationMapping := resolveYAMLAlias(annotationNode)
					if annotationMapping == nil || annotationMapping.Kind != yaml.MappingNode {
						continue
					}
					keyNode, valueNode, hasKind := resolveMappingEntry(annotationMapping, "kind", make(map[*yaml.Node]bool))
					if hasKind && valueNode != nil && valueNode.Kind == yaml.ScalarNode && valueNode.ShortTag() == "!!null" {
						line, column := annotationNodePosition(keyNode, valueNode)
						errs = append(errs, ParseError{
							File:    file,
							Line:    line,
							Column:  column,
							Message: `annotation kind must be a string ("deployment" or "incident"), not null`,
						})
					}
					limitKeyNode, limitValueNode, hasLimit := resolveMappingEntry(annotationMapping, "limit", make(map[*yaml.Node]bool))
					if hasLimit && (limitValueNode == nil || limitValueNode.Kind != yaml.ScalarNode || limitValueNode.ShortTag() != "!!int") {
						line, column := annotationNodePosition(limitKeyNode, limitValueNode)
						widgetPath := fmt.Sprintf("sections[%d].rows[%d].widgets[%d].annotations[%d].limit", sectionIndex, rowIndex, widgetIndex, annotationIndex)
						errs = append(errs, ParseError{
							File:    file,
							Line:    line,
							Column:  column,
							Message: fmt.Sprintf("%s must be an integer", widgetPath),
						})
					}
				}
			}
		}
	}
	return errs
}

func annotationNodePosition(keyNode, valueNode *yaml.Node) (int, int) {
	line := 1
	column := 1
	if keyNode != nil && keyNode.Line > 0 {
		line = keyNode.Line
		column = max(keyNode.Column, 1)
	}
	if valueNode != nil && valueNode.Line > 0 {
		line = valueNode.Line
		if valueNode.Column > 0 {
			column = valueNode.Column
		}
	}
	return line, column
}

func findInvalidWidgetTreemapFields(file string, rootMapping *yaml.Node) ParseErrors {
	_, sectionsNode, found := resolveMappingEntry(rootMapping, "sections", make(map[*yaml.Node]bool))
	if !found || sectionsNode == nil || sectionsNode.Kind != yaml.SequenceNode {
		return nil
	}

	treemapFields := []string{"treemap_labels", "treemap_colour"}

	var errs ParseErrors
	for sectionIndex, sectionNode := range sectionsNode.Content {
		resolvedSection := resolveYAMLAlias(sectionNode)
		sectionLabel := fmt.Sprintf("#%d", sectionIndex)
		if _, idNode, hasID := resolveMappingEntry(resolvedSection, "id", make(map[*yaml.Node]bool)); hasID && idNode != nil && idNode.Kind == yaml.ScalarNode && strings.TrimSpace(idNode.Value) != "" {
			sectionLabel = fmt.Sprintf("%q", idNode.Value)
		}
		_, rowsNode, hasRows := resolveMappingEntry(resolvedSection, "rows", make(map[*yaml.Node]bool))
		if !hasRows || rowsNode == nil || rowsNode.Kind != yaml.SequenceNode {
			continue
		}
		for rowIndex, rowNode := range rowsNode.Content {
			_, widgetsNode, hasWidgets := resolveMappingEntry(resolveYAMLAlias(rowNode), "widgets", make(map[*yaml.Node]bool))
			if !hasWidgets || widgetsNode == nil || widgetsNode.Kind != yaml.SequenceNode {
				continue
			}
			for widgetIndex, widgetNode := range widgetsNode.Content {
				widgetMapping := resolveYAMLAlias(widgetNode)
				if widgetMapping == nil || widgetMapping.Kind != yaml.MappingNode {
					continue
				}
				for _, field := range treemapFields {
					keyNode, valueNode, exists := resolveMappingEntry(widgetMapping, field, make(map[*yaml.Node]bool))
					if !exists || valueNode == nil || valueNode.Kind != yaml.ScalarNode {
						continue
					}
					widgetPath := fmt.Sprintf("section %s row %d widget %d (%s)", sectionLabel, rowIndex, widgetIndex, field)
					if valueNode.ShortTag() == "!!null" {
						errs = append(errs, ParseError{
							File:    file,
							Line:    max(valueNode.Line, max(keyNode.Line, 1)),
							Column:  max(valueNode.Column, max(keyNode.Column, 1)),
							Message: fmt.Sprintf("%s: %s must be a non-empty string, not null", widgetPath, field),
						})
						continue
					}
					if valueNode.ShortTag() == "!!str" && strings.TrimSpace(valueNode.Value) == "" {
						errs = append(errs, ParseError{
							File:    file,
							Line:    max(valueNode.Line, max(keyNode.Line, 1)),
							Column:  max(valueNode.Column, max(keyNode.Column, 1)),
							Message: fmt.Sprintf("%s: %s must not be empty", widgetPath, field),
						})
					}
				}
			}
		}
	}
	return errs
}

func findInvalidWidgetScatterFields(file string, rootMapping *yaml.Node) ParseErrors {
	_, sectionsNode, found := resolveMappingEntry(rootMapping, "sections", make(map[*yaml.Node]bool))
	if !found || sectionsNode == nil || sectionsNode.Kind != yaml.SequenceNode {
		return nil
	}

	scatterStringFields := []string{"x_query", "y_query", "x_label", "y_label", "x_unit", "y_unit"}

	var errs ParseErrors
	for _, sectionNode := range sectionsNode.Content {
		sectionMapping := resolveYAMLAlias(sectionNode)
		sectionID := ""
		if _, idNode, hasID := resolveMappingEntry(sectionMapping, "id", make(map[*yaml.Node]bool)); hasID && idNode != nil && idNode.Kind == yaml.ScalarNode {
			sectionID = idNode.Value
		}
		_, rowsNode, hasRows := resolveMappingEntry(sectionMapping, "rows", make(map[*yaml.Node]bool))
		if !hasRows || rowsNode == nil || rowsNode.Kind != yaml.SequenceNode {
			continue
		}
		for rowIndex, rowNode := range rowsNode.Content {
			_, widgetsNode, hasWidgets := resolveMappingEntry(resolveYAMLAlias(rowNode), "widgets", make(map[*yaml.Node]bool))
			if !hasWidgets || widgetsNode == nil || widgetsNode.Kind != yaml.SequenceNode {
				continue
			}
			for widgetIndex, widgetNode := range widgetsNode.Content {
				widgetMapping := resolveYAMLAlias(widgetNode)
				if widgetMapping == nil || widgetMapping.Kind != yaml.MappingNode {
					continue
				}
				for _, field := range scatterStringFields {
					keyNode, valueNode, exists := resolveMappingEntry(widgetMapping, field, make(map[*yaml.Node]bool))
					if !exists || valueNode == nil || valueNode.Kind != yaml.ScalarNode {
						continue
					}
					if valueNode.ShortTag() == "!!null" {
						errs = append(errs, ParseError{
							File:   file,
							Line:   max(valueNode.Line, max(keyNode.Line, 1)),
							Column: max(valueNode.Column, max(keyNode.Column, 1)),
							Message: fmt.Sprintf(
								"section %q row %d widget %d (%s): %s must be a non-empty string, not null",
								sectionID, rowIndex, widgetIndex, field, field,
							),
						})
						continue
					}
					if valueNode.ShortTag() == "!!str" && strings.TrimSpace(valueNode.Value) == "" {
						errs = append(errs, ParseError{
							File:   file,
							Line:   max(valueNode.Line, max(keyNode.Line, 1)),
							Column: max(valueNode.Column, max(keyNode.Column, 1)),
							Message: fmt.Sprintf(
								"section %q row %d widget %d (%s): %s must not be empty",
								sectionID, rowIndex, widgetIndex, field, field,
							),
						})
					}
				}
				maxKeyNode, maxValueNode, hasMaxPoints := resolveMappingEntry(widgetMapping, "max_points", make(map[*yaml.Node]bool))
				if hasMaxPoints && maxValueNode != nil && maxValueNode.Kind == yaml.ScalarNode {
					if maxValueNode.ShortTag() == "!!null" {
						errs = append(errs, ParseError{
							File:   file,
							Line:   max(maxValueNode.Line, max(maxKeyNode.Line, 1)),
							Column: max(maxValueNode.Column, max(maxKeyNode.Column, 1)),
							Message: fmt.Sprintf(
								"section %q row %d widget %d (max_points): max_points must be an integer between 1 and 5000, not null",
								sectionID, rowIndex, widgetIndex,
							),
						})
					} else if maxValueNode.ShortTag() == "!!float" {
						errs = append(errs, ParseError{
							File:   file,
							Line:   max(maxValueNode.Line, max(maxKeyNode.Line, 1)),
							Column: max(maxValueNode.Column, max(maxKeyNode.Column, 1)),
							Message: fmt.Sprintf(
								"section %q row %d widget %d (max_points): max_points must be an integer between 1 and 5000",
								sectionID, rowIndex, widgetIndex,
							),
						})
					}
				}
			}
		}
	}
	return errs
}

func findInvalidWidgetCalendarHeatmapFields(file string, rootMapping *yaml.Node) ParseErrors {
	_, sectionsNode, found := resolveMappingEntry(rootMapping, "sections", make(map[*yaml.Node]bool))
	if !found || sectionsNode == nil || sectionsNode.Kind != yaml.SequenceNode {
		return nil
	}

	fields := []struct {
		key          string
		nullMessage  string
		emptyMessage string
	}{
		{
			key:          "time_zone",
			nullMessage:  "time_zone must be a non-empty IANA time zone string, not null",
			emptyMessage: "time_zone must not be empty",
		},
		{
			key:          "week_start",
			nullMessage:  "week_start must be a non-empty string, not null",
			emptyMessage: "week_start must not be empty",
		},
		{
			key:          "colour_scale",
			nullMessage:  "colour_scale must be a non-empty string, not null",
			emptyMessage: "colour_scale must not be empty",
		},
	}

	var errs ParseErrors
	for sectionIndex, sectionNode := range sectionsNode.Content {
		sectionMapping := resolveYAMLAlias(sectionNode)
		if sectionMapping == nil || sectionMapping.Kind != yaml.MappingNode {
			continue
		}
		sectionID := fmt.Sprintf("#%d", sectionIndex)
		if _, idNode, hasID := resolveMappingEntry(sectionMapping, "id", make(map[*yaml.Node]bool)); hasID && idNode != nil && idNode.Kind == yaml.ScalarNode && strings.TrimSpace(idNode.Value) != "" {
			sectionID = idNode.Value
		}

		_, rowsNode, hasRows := resolveMappingEntry(sectionMapping, "rows", make(map[*yaml.Node]bool))
		if !hasRows || rowsNode == nil || rowsNode.Kind != yaml.SequenceNode {
			continue
		}
		for rowIndex, rowNode := range rowsNode.Content {
			_, widgetsNode, hasWidgets := resolveMappingEntry(resolveYAMLAlias(rowNode), "widgets", make(map[*yaml.Node]bool))
			if !hasWidgets || widgetsNode == nil || widgetsNode.Kind != yaml.SequenceNode {
				continue
			}
			for widgetIndex, widgetNode := range widgetsNode.Content {
				widgetMapping := resolveYAMLAlias(widgetNode)
				if widgetMapping == nil || widgetMapping.Kind != yaml.MappingNode {
					continue
				}
				pathPrefix := fmt.Sprintf("section %q row %d widget %d", sectionID, rowIndex, widgetIndex)

				for _, field := range fields {
					keyNode, valueNode, exists := resolveMappingEntry(widgetMapping, field.key, make(map[*yaml.Node]bool))
					if !exists || valueNode == nil || valueNode.Kind != yaml.ScalarNode {
						continue
					}
					switch {
					case valueNode.ShortTag() == "!!null":
						errs = append(errs, ParseError{
							File:    file,
							Line:    max(valueNode.Line, max(keyNode.Line, 1)),
							Column:  max(valueNode.Column, max(keyNode.Column, 1)),
							Message: fmt.Sprintf("%s (%s): %s", pathPrefix, field.key, field.nullMessage),
						})
					case strings.TrimSpace(valueNode.Value) == "":
						errs = append(errs, ParseError{
							File:    file,
							Line:    max(valueNode.Line, max(keyNode.Line, 1)),
							Column:  max(valueNode.Column, max(keyNode.Column, 1)),
							Message: fmt.Sprintf("%s (%s): %s", pathPrefix, field.key, field.emptyMessage),
						})
					}
				}
			}
		}
	}
	return errs
}

func findInvalidWidgetFunnelFields(file string, rootMapping *yaml.Node) ParseErrors {
	_, sectionsNode, found := resolveMappingEntry(rootMapping, "sections", make(map[*yaml.Node]bool))
	if !found || sectionsNode == nil || sectionsNode.Kind != yaml.SequenceNode {
		return nil
	}

	strictOptionalStepFields := []string{"id", "query", "formula", "agg"}
	var errs ParseErrors
	for sectionIndex, sectionNode := range sectionsNode.Content {
		sectionMapping := resolveYAMLAlias(sectionNode)
		sectionID := fmt.Sprintf("#%d", sectionIndex)
		if _, idNode, hasID := resolveMappingEntry(sectionMapping, "id", make(map[*yaml.Node]bool)); hasID && idNode != nil && idNode.Kind == yaml.ScalarNode && idNode.Value != "" {
			sectionID = idNode.Value
		}
		_, rowsNode, hasRows := resolveMappingEntry(sectionMapping, "rows", make(map[*yaml.Node]bool))
		if !hasRows || rowsNode == nil || rowsNode.Kind != yaml.SequenceNode {
			continue
		}
		for rowIndex, rowNode := range rowsNode.Content {
			_, widgetsNode, hasWidgets := resolveMappingEntry(resolveYAMLAlias(rowNode), "widgets", make(map[*yaml.Node]bool))
			if !hasWidgets || widgetsNode == nil || widgetsNode.Kind != yaml.SequenceNode {
				continue
			}
			for widgetIndex, widgetNode := range widgetsNode.Content {
				widgetMapping := resolveYAMLAlias(widgetNode)
				if widgetMapping == nil || widgetMapping.Kind != yaml.MappingNode {
					continue
				}
				widgetPrefix := fmt.Sprintf("section %q row %d widget %d", sectionID, rowIndex, widgetIndex)

				if layoutKeyNode, layoutValueNode, hasLayout := resolveMappingEntry(widgetMapping, "funnel_layout", make(map[*yaml.Node]bool)); hasLayout && layoutValueNode != nil && layoutValueNode.Kind == yaml.ScalarNode {
					if layoutValueNode.ShortTag() == "!!null" {
						errs = append(errs, ParseError{
							File:    file,
							Line:    max(layoutValueNode.Line, max(layoutKeyNode.Line, 1)),
							Column:  max(layoutValueNode.Column, max(layoutKeyNode.Column, 1)),
							Message: fmt.Sprintf(`%s (funnel_layout): funnel_layout must be a string ("vertical" or "horizontal"), not null`, widgetPrefix),
						})
					} else if layoutValueNode.ShortTag() == "!!str" && layoutValueNode.Value == "" {
						errs = append(errs, ParseError{
							File:    file,
							Line:    max(layoutValueNode.Line, max(layoutKeyNode.Line, 1)),
							Column:  max(layoutValueNode.Column, max(layoutKeyNode.Column, 1)),
							Message: fmt.Sprintf(`%s (funnel_layout): funnel_layout must not be empty (must be "vertical" or "horizontal")`, widgetPrefix),
						})
					}
				}

				stepsKeyNode, stepsValueNode, hasSteps := resolveMappingEntry(widgetMapping, "steps", make(map[*yaml.Node]bool))
				if !hasSteps || stepsValueNode == nil {
					continue
				}
				if stepsValueNode.Kind == yaml.ScalarNode && stepsValueNode.ShortTag() == "!!null" {
					errs = append(errs, ParseError{
						File:    file,
						Line:    max(stepsValueNode.Line, max(stepsKeyNode.Line, 1)),
						Column:  max(stepsValueNode.Column, max(stepsKeyNode.Column, 1)),
						Message: fmt.Sprintf("%s (steps): steps must be a list, not null", widgetPrefix),
					})
					continue
				}
				if stepsValueNode.Kind != yaml.SequenceNode {
					continue
				}
				for stepIndex, stepElementNode := range stepsValueNode.Content {
					resolvedStep := resolveYAMLAlias(stepElementNode)
					if resolvedStep == nil {
						continue
					}
					stepField := fmt.Sprintf("steps[%d]", stepIndex)
					if resolvedStep.Kind == yaml.ScalarNode && resolvedStep.ShortTag() == "!!null" {
						errs = append(errs, ParseError{
							File:    file,
							Line:    max(resolvedStep.Line, 1),
							Column:  max(resolvedStep.Column, 1),
							Message: fmt.Sprintf("%s (%s): funnel step must be a mapping, not null", widgetPrefix, stepField),
						})
						continue
					}
					if resolvedStep.Kind != yaml.MappingNode {
						continue
					}
					if labelKey, labelValue, hasLabel := resolveMappingEntry(resolvedStep, "label", make(map[*yaml.Node]bool)); hasLabel && labelValue != nil && labelValue.Kind == yaml.ScalarNode && labelValue.ShortTag() == "!!null" {
						errs = append(errs, ParseError{
							File:    file,
							Line:    max(labelValue.Line, max(labelKey.Line, 1)),
							Column:  max(labelValue.Column, max(labelKey.Column, 1)),
							Message: fmt.Sprintf("%s (%s.label): funnel step label must be a string, not null", widgetPrefix, stepField),
						})
					}
					for _, fieldKey := range strictOptionalStepFields {
						fieldKeyNode, fieldValueNode, exists := resolveMappingEntry(resolvedStep, fieldKey, make(map[*yaml.Node]bool))
						if !exists || fieldValueNode == nil || fieldValueNode.Kind != yaml.ScalarNode {
							continue
						}
						if fieldValueNode.ShortTag() == "!!null" {
							errs = append(errs, ParseError{
								File:    file,
								Line:    max(fieldValueNode.Line, max(fieldKeyNode.Line, 1)),
								Column:  max(fieldValueNode.Column, max(fieldKeyNode.Column, 1)),
								Message: fmt.Sprintf("%s (%s.%s): funnel step %s must be a non-empty string, not null", widgetPrefix, stepField, fieldKey, fieldKey),
							})
						} else if fieldValueNode.ShortTag() == "!!str" && strings.TrimSpace(fieldValueNode.Value) == "" {
							errs = append(errs, ParseError{
								File:    file,
								Line:    max(fieldValueNode.Line, max(fieldKeyNode.Line, 1)),
								Column:  max(fieldValueNode.Column, max(fieldKeyNode.Column, 1)),
								Message: fmt.Sprintf("%s (%s.%s): funnel step %s must not be empty", widgetPrefix, stepField, fieldKey, fieldKey),
							})
						}
					}
				}
			}
		}
	}
	return errs
}

func findInvalidWidgetGeoMapFields(file string, rootMapping *yaml.Node) ParseErrors {
	_, sectionsNode, found := resolveMappingEntry(rootMapping, "sections", make(map[*yaml.Node]bool))
	if !found || sectionsNode == nil || sectionsNode.Kind != yaml.SequenceNode {
		return nil
	}

	var errs ParseErrors
	for sectionIndex, sectionNode := range sectionsNode.Content {
		sectionMapping := resolveYAMLAlias(sectionNode)
		if sectionMapping == nil || sectionMapping.Kind != yaml.MappingNode {
			continue
		}
		sectionID := fmt.Sprintf("#%d", sectionIndex)
		if _, idNode, hasID := resolveMappingEntry(sectionMapping, "id", make(map[*yaml.Node]bool)); hasID && idNode != nil && idNode.Kind == yaml.ScalarNode && strings.TrimSpace(idNode.Value) != "" {
			sectionID = idNode.Value
		}

		_, rowsNode, hasRows := resolveMappingEntry(sectionMapping, "rows", make(map[*yaml.Node]bool))
		if !hasRows || rowsNode == nil || rowsNode.Kind != yaml.SequenceNode {
			continue
		}
		for rowIndex, rowNode := range rowsNode.Content {
			_, widgetsNode, hasWidgets := resolveMappingEntry(resolveYAMLAlias(rowNode), "widgets", make(map[*yaml.Node]bool))
			if !hasWidgets || widgetsNode == nil || widgetsNode.Kind != yaml.SequenceNode {
				continue
			}
			for widgetIndex, widgetNode := range widgetsNode.Content {
				widgetMapping := resolveYAMLAlias(widgetNode)
				if widgetMapping == nil || widgetMapping.Kind != yaml.MappingNode {
					continue
				}
				pathPrefix := fmt.Sprintf("section %q row %d widget %d", sectionID, rowIndex, widgetIndex)

				if keyNode, valueNode, exists := resolveMappingEntry(widgetMapping, "map_scope", make(map[*yaml.Node]bool)); exists && valueNode != nil && valueNode.Kind == yaml.ScalarNode {
					switch {
					case valueNode.ShortTag() == "!!null":
						errs = append(errs, ParseError{
							File:    file,
							Line:    max(valueNode.Line, max(keyNode.Line, 1)),
							Column:  max(valueNode.Column, max(keyNode.Column, 1)),
							Message: pathPrefix + ` (map_scope): map_scope must be a non-empty string ("world", "us_states", or "europe"), not null`,
						})
					case valueNode.Value == "":
						errs = append(errs, ParseError{
							File:    file,
							Line:    max(valueNode.Line, max(keyNode.Line, 1)),
							Column:  max(valueNode.Column, max(keyNode.Column, 1)),
							Message: pathPrefix + ` (map_scope): map_scope must not be empty (must be "world", "us_states", or "europe")`,
						})
					}
				}

				if keyNode, valueNode, exists := resolveMappingEntry(widgetMapping, "region_dimension", make(map[*yaml.Node]bool)); exists && valueNode != nil && valueNode.Kind == yaml.ScalarNode {
					switch {
					case valueNode.ShortTag() == "!!null":
						errs = append(errs, ParseError{
							File:    file,
							Line:    max(valueNode.Line, max(keyNode.Line, 1)),
							Column:  max(valueNode.Column, max(keyNode.Column, 1)),
							Message: pathPrefix + " (region_dimension): region_dimension must be a non-empty string, not null",
						})
					case valueNode.Value == "":
						errs = append(errs, ParseError{
							File:    file,
							Line:    max(valueNode.Line, max(keyNode.Line, 1)),
							Column:  max(valueNode.Column, max(keyNode.Column, 1)),
							Message: pathPrefix + " (region_dimension): region_dimension must not be empty",
						})
					}
				}
			}
		}
	}
	return errs
}

func resolveMappingEntry(mapping *yaml.Node, key string, visited map[*yaml.Node]bool) (*yaml.Node, *yaml.Node, bool) {
	mapping = resolveYAMLAlias(mapping)
	if mapping == nil || mapping.Kind != yaml.MappingNode || visited[mapping] {
		return nil, nil, false
	}
	visited[mapping] = true
	defer delete(visited, mapping)

	for index := 0; index+1 < len(mapping.Content); index += 2 {
		keyNode := mapping.Content[index]
		if keyNode.Kind == yaml.ScalarNode && keyNode.Value == key && keyNode.Tag != "!!merge" {
			return keyNode, resolveYAMLAlias(mapping.Content[index+1]), true
		}
	}

	for index := 0; index+1 < len(mapping.Content); index += 2 {
		keyNode := mapping.Content[index]
		if keyNode.Kind != yaml.ScalarNode || (keyNode.Tag != "!!merge" && keyNode.Value != "<<") {
			continue
		}
		mergeTarget := resolveYAMLAlias(mapping.Content[index+1])
		if mergeTarget == nil {
			continue
		}
		switch mergeTarget.Kind {
		case yaml.MappingNode:
			if foundKey, foundValue, ok := resolveMappingEntry(mergeTarget, key, visited); ok {
				return foundKey, foundValue, true
			}
		case yaml.SequenceNode:
			for _, element := range mergeTarget.Content {
				if foundKey, foundValue, ok := resolveMappingEntry(element, key, visited); ok {
					return foundKey, foundValue, true
				}
			}
		}
	}
	return nil, nil, false
}

func resolveYAMLAlias(node *yaml.Node) *yaml.Node {
	for depth := 0; node != nil && node.Kind == yaml.AliasNode && node.Alias != nil && depth < 16; depth++ {
		node = node.Alias
	}
	return node
}

func mappingValue(mapping *yaml.Node, key string) *yaml.Node {
	_, valueNode := mappingEntry(mapping, key)
	return resolveYAMLAlias(valueNode)
}

func mappingEntry(mapping *yaml.Node, key string) (*yaml.Node, *yaml.Node) {
	return mappingEntryWithDepth(mapping, key, 0)
}

func mappingEntryWithDepth(mapping *yaml.Node, key string, depth int) (*yaml.Node, *yaml.Node) {
	if mapping == nil || mapping.Kind != yaml.MappingNode || depth > 16 {
		return nil, nil
	}
	for index := 0; index+1 < len(mapping.Content); index += 2 {
		keyNode := mapping.Content[index]
		if keyNode.Kind == yaml.ScalarNode && !isYAMLMergeKey(keyNode) && keyNode.Value == key {
			return keyNode, mapping.Content[index+1]
		}
	}
	for index := 0; index+1 < len(mapping.Content); index += 2 {
		keyNode := mapping.Content[index]
		if !isYAMLMergeKey(keyNode) {
			continue
		}
		mergedValue := resolveYAMLAlias(mapping.Content[index+1])
		if mergedValue == nil {
			continue
		}
		switch mergedValue.Kind {
		case yaml.MappingNode:
			if foundKey, foundValue := mappingEntryWithDepth(mergedValue, key, depth+1); foundKey != nil {
				return foundKey, foundValue
			}
		case yaml.SequenceNode:
			for _, item := range mergedValue.Content {
				if foundKey, foundValue := mappingEntryWithDepth(resolveYAMLAlias(item), key, depth+1); foundKey != nil {
					return foundKey, foundValue
				}
			}
		}
	}
	return nil, nil
}

func isYAMLMergeKey(node *yaml.Node) bool {
	return node != nil && node.Kind == yaml.ScalarNode && node.ShortTag() == "!!merge"
}

func nodePosition(node *yaml.Node, data []byte) (int, int) {
	if node != nil && node.Line > 0 {
		column := node.Column
		if column <= 0 {
			column = fallbackColumnForLine(data, node.Line)
		}
		return node.Line, column
	}
	return 1, 1
}

func parseYAMLErrorLocation(err error, data []byte, root *yaml.Node) (int, int, string) {
	message := strings.TrimSpace(err.Error())
	message = strings.TrimPrefix(message, "yaml: ")

	line := 1
	if match := yamlLinePattern.FindStringSubmatch(message); len(match) == 2 {
		if parsed, convErr := strconv.Atoi(match[1]); convErr == nil && parsed > 0 {
			line = parsed
		}
	}

	column := 0
	if match := yamlColumnPattern.FindStringSubmatch(message); len(match) == 2 {
		if parsed, convErr := strconv.Atoi(match[1]); convErr == nil && parsed > 0 {
			column = parsed
		}
	}

	if sub := yamlTypeErrorLinePrefix.FindStringSubmatch(message); len(sub) == 3 {
		message = strings.TrimSpace(sub[2])
	}

	if column <= 0 && root != nil {
		column = findNodeColumnOnLine(root, line, "")
	}
	if column <= 0 {
		column = fallbackColumnForLine(data, line)
	}
	return line, column, message
}

func parseTypeErrorEntry(entry string, data []byte, root *yaml.Node) (int, int, string) {
	trimmed := strings.TrimSpace(entry)
	line := 1
	message := trimmed
	if match := yamlTypeErrorLinePrefix.FindStringSubmatch(trimmed); len(match) == 3 {
		if parsed, convErr := strconv.Atoi(match[1]); convErr == nil && parsed > 0 {
			line = parsed
		}
		message = strings.TrimSpace(match[2])
	}

	targetField := ""
	if match := yamlUnknownFieldPattern.FindStringSubmatch(message); len(match) == 2 {
		targetField = match[1]
	}

	column := findNodeColumnOnLine(root, line, targetField)
	if column <= 0 {
		column = fallbackColumnForLine(data, line)
	}
	return line, column, message
}

func findNodeColumnOnLine(root *yaml.Node, line int, keyName string) int {
	if root == nil || line <= 0 {
		return 0
	}
	var fallbackCol int
	var walk func(node *yaml.Node) int
	walk = func(node *yaml.Node) int {
		if node == nil {
			return 0
		}
		if node.Kind == yaml.MappingNode {
			for index := 0; index+1 < len(node.Content); index += 2 {
				keyNode := node.Content[index]
				valNode := node.Content[index+1]
				if keyName != "" && keyNode.Line == line && keyNode.Value == keyName && keyNode.Column > 0 {
					return keyNode.Column
				}
				if keyName == "" && valNode.Line == line && valNode.Column > 0 && fallbackCol == 0 {
					fallbackCol = valNode.Column
				}
				if keyName == "" && keyNode.Line == line && keyNode.Column > 0 && fallbackCol == 0 {
					fallbackCol = keyNode.Column
				}
				if found := walk(valNode); found > 0 {
					return found
				}
			}
			return 0
		}
		if keyName == "" && node.Line == line && node.Column > 0 && fallbackCol == 0 {
			fallbackCol = node.Column
		}
		for _, child := range node.Content {
			if found := walk(child); found > 0 {
				return found
			}
		}
		return 0
	}
	if found := walk(root); found > 0 {
		return found
	}
	return fallbackCol
}

func fallbackColumnForLine(data []byte, line int) int {
	if line <= 0 || len(data) == 0 {
		return 1
	}
	lines := strings.Split(string(data), "\n")
	if line > len(lines) {
		return 1
	}
	text := strings.TrimSuffix(lines[line-1], "\r")
	if tabIdx := strings.IndexByte(text, '\t'); tabIdx >= 0 {
		return tabIdx + 1
	}
	for index := 0; index < len(text); index++ {
		if text[index] != ' ' {
			return index + 1
		}
	}
	return 1
}
