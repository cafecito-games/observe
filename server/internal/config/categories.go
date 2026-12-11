// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package config

import (
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// Canonical Sentry envelope categories supported by Observe.
// These exact lowercase names form the single source of truth shared by config
// validation, protocol classification, ingest enforcement, and scoped tokens.
const (
	CategoryTraceMetric  = "trace_metric"
	CategoryLog          = "log"
	CategoryEvent        = "event"
	CategoryAttachment   = "attachment"
	CategoryFeedback     = "feedback"
	CategoryTransaction  = "transaction"
	CategorySession      = "session"
	CategoryClientReport = "client_report"
)

var canonicalEnvelopeCategories = []string{
	CategoryTraceMetric,
	CategoryLog,
	CategoryEvent,
	CategoryAttachment,
	CategoryFeedback,
	CategoryTransaction,
	CategorySession,
	CategoryClientReport,
}

var canonicalEnvelopeCategorySet = map[string]struct{}{
	CategoryTraceMetric:  {},
	CategoryLog:          {},
	CategoryEvent:        {},
	CategoryAttachment:   {},
	CategoryFeedback:     {},
	CategoryTransaction:  {},
	CategorySession:      {},
	CategoryClientReport: {},
}

// CanonicalEnvelopeCategories returns the canonical envelope category names
// supported by Observe in deterministic order.
func CanonicalEnvelopeCategories() []string {
	return slices.Clone(canonicalEnvelopeCategories)
}

// IsValidEnvelopeCategory reports whether category is an exact canonical
// lowercase envelope category name.
func IsValidEnvelopeCategory(category string) bool {
	_, ok := canonicalEnvelopeCategorySet[category]
	return ok
}

// ValidateAllowedCategories checks a project's optional allowed_categories
// setting fail-closed. A nil pointer means no category restriction is
// configured (legacy allow-all). A non-nil pointer to an empty slice is a
// valid explicit deny-all policy.
func ValidateAllowedCategories(categories *[]string) error {
	_, err := BuildAllowedCategorySet(categories)
	return err
}

// BuildAllowedCategorySet validates categories and compiles it into a lookup
// set. It returns (nil, nil) when categories is nil (unrestricted legacy
// behavior), or a non-nil (possibly empty) map when an explicit policy is
// configured.
func BuildAllowedCategorySet(categories *[]string) (map[string]struct{}, error) {
	if categories == nil {
		return nil, nil
	}

	validList := strings.Join(canonicalEnvelopeCategories, ", ")
	allowed := make(map[string]struct{}, len(*categories))
	var errs []error

	for index, raw := range *categories {
		if strings.TrimSpace(raw) == "" {
			errs = append(errs, fmt.Errorf("allowed_categories[%d]: category name must not be empty (valid: %s)", index, validList))
			continue
		}
		if !IsValidEnvelopeCategory(raw) {
			normalized := strings.ToLower(strings.TrimSpace(raw))
			switch normalized {
			case "user_report":
				errs = append(errs, fmt.Errorf(
					"allowed_categories[%d]: unknown category %q (wire user_report items are covered by %q; valid: %s)",
					index, raw, CategoryFeedback, validList,
				))
			case "metric", "metrics", "metric_bucket":
				errs = append(errs, fmt.Errorf(
					"allowed_categories[%d]: unknown category %q (use %q for metrics; valid: %s)",
					index, raw, CategoryTraceMetric, validList,
				))
			default:
				errs = append(errs, fmt.Errorf(
					"allowed_categories[%d]: unknown category %q (must use exact lowercase canonical name; valid: %s; wire user_report items are covered by %q)",
					index, raw, validList, CategoryFeedback,
				))
			}
			continue
		}
		if _, exists := allowed[raw]; exists {
			errs = append(errs, fmt.Errorf("allowed_categories[%d]: duplicate category %q", index, raw))
			continue
		}
		allowed[raw] = struct{}{}
	}

	if len(errs) > 0 {
		return nil, errors.Join(errs...)
	}
	return allowed, nil
}

// validateAllowedCategoriesYAML inspects the raw YAML AST for
// projects[].allowed_categories before defaults/validation run.
//
// gopkg.in/yaml.v3 silently drops null elements when decoding a sequence into
// []string (so [trace_metric, null] would quietly activate a partial policy)
// and sets *[]string to nil on an explicitly blank or null value (making
// `allowed_categories:` indistinguishable from an omitted field). Checking the
// YAML nodes directly ensures every null or non-string entry fails closed.
func validateAllowedCategoriesYAML(data []byte) error {
	var doc yaml.Node
	decoder := yaml.NewDecoder(strings.NewReader(string(data)))
	if err := decoder.Decode(&doc); err != nil {
		if errors.Is(err, io.EOF) {
			return nil
		}
		return fmt.Errorf("parse config yaml: %w", err)
	}

	root := derefYAMLAlias(&doc)
	if root == nil {
		return nil
	}
	if root.Kind == yaml.DocumentNode {
		if len(root.Content) == 0 {
			return nil
		}
		root = derefYAMLAlias(root.Content[0])
	}
	if root == nil || root.Kind != yaml.MappingNode {
		return nil
	}

	projectsNode, ok := lookupYAMLMappingValue(root, "projects", make(map[*yaml.Node]struct{}))
	if !ok {
		return nil
	}
	projectsNode = derefYAMLAlias(projectsNode)
	if projectsNode == nil || projectsNode.Kind != yaml.SequenceNode {
		return nil
	}

	validList := strings.Join(canonicalEnvelopeCategories, ", ")
	var errs []error

	for projectIndex, rawProject := range projectsNode.Content {
		projectNode := derefYAMLAlias(rawProject)
		if projectNode == nil || projectNode.Kind != yaml.MappingNode {
			continue
		}

		categoriesNode, present := lookupYAMLMappingValue(projectNode, "allowed_categories", make(map[*yaml.Node]struct{}))
		if !present {
			continue
		}
		categoriesNode = derefYAMLAlias(categoriesNode)
		if categoriesNode == nil || (categoriesNode.Kind == yaml.ScalarNode && categoriesNode.ShortTag() == "!!null") {
			errs = append(errs, fmt.Errorf(
				"projects[%d]: allowed_categories must be a list of canonical category names, not null (omit allowed_categories for legacy allow-all or use [] to deny all; valid: %s)",
				projectIndex, validList,
			))
			continue
		}
		if categoriesNode.Kind != yaml.SequenceNode {
			errs = append(errs, fmt.Errorf(
				"projects[%d]: allowed_categories must be a list of canonical category names (valid: %s)",
				projectIndex, validList,
			))
			continue
		}

		for itemIndex, rawItem := range categoriesNode.Content {
			itemNode := derefYAMLAlias(rawItem)
			if itemNode == nil || (itemNode.Kind == yaml.ScalarNode && itemNode.ShortTag() == "!!null") {
				errs = append(errs, fmt.Errorf(
					"projects[%d]: allowed_categories[%d]: category name must not be null (valid: %s)",
					projectIndex, itemIndex, validList,
				))
				continue
			}
			if itemNode.Kind != yaml.ScalarNode || itemNode.ShortTag() != "!!str" {
				errs = append(errs, fmt.Errorf(
					"projects[%d]: allowed_categories[%d]: category name must be a string (valid: %s)",
					projectIndex, itemIndex, validList,
				))
			}
		}
	}

	return errors.Join(errs...)
}

func derefYAMLAlias(node *yaml.Node) *yaml.Node {
	visited := make(map[*yaml.Node]struct{})
	for node != nil && node.Kind == yaml.AliasNode {
		if _, seen := visited[node]; seen {
			return nil
		}
		visited[node] = struct{}{}
		node = node.Alias
	}
	return node
}

// lookupYAMLMappingValue finds key in a YAML MappingNode, honoring explicit
// keys before YAML merge keys (<<).
func lookupYAMLMappingValue(mapping *yaml.Node, key string, visited map[*yaml.Node]struct{}) (*yaml.Node, bool) {
	mapping = derefYAMLAlias(mapping)
	if mapping == nil || mapping.Kind != yaml.MappingNode {
		return nil, false
	}
	if _, seen := visited[mapping]; seen {
		return nil, false
	}
	visited[mapping] = struct{}{}

	var merges []*yaml.Node
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		kNode := derefYAMLAlias(mapping.Content[i])
		vNode := mapping.Content[i+1]
		if kNode == nil || kNode.Kind != yaml.ScalarNode {
			continue
		}
		if kNode.Value == "<<" && kNode.ShortTag() == "!!merge" {
			merges = append(merges, vNode)
			continue
		}
		var keyName string
		if err := kNode.Decode(&keyName); err == nil && keyName == key {
			return vNode, true
		}
	}

	for _, mergeVal := range merges {
		resolved := derefYAMLAlias(mergeVal)
		if resolved == nil {
			continue
		}
		switch resolved.Kind {
		case yaml.MappingNode:
			if found, ok := lookupYAMLMappingValue(resolved, key, visited); ok {
				return found, true
			}
		case yaml.SequenceNode:
			for _, elem := range resolved.Content {
				if found, ok := lookupYAMLMappingValue(elem, key, visited); ok {
					return found, true
				}
			}
		}
	}
	return nil, false
}
