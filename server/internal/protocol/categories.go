// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package protocol

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/cafecito-games/observe/server/internal/config"
)

// ErrCategoryDisallowed is returned when an envelope is refused by an active
// category policy (including an explicit empty deny-all policy, disallowed
// item types, unknown item types, or disallowed wire aliases).
var ErrCategoryDisallowed = errors.New("envelope category not allowed")

// wireItemHeaderCategories maps every wire item header type whose canonical
// category is fixed by the header alone. Wire "event" is classified separately
// because Sentry v2 feedback arrives as wire "event" with payload type
// "feedback".
var wireItemHeaderCategories = map[string]string{
	"trace_metric":  config.CategoryTraceMetric,
	"log":           config.CategoryLog,
	"attachment":    config.CategoryAttachment,
	"feedback":      config.CategoryFeedback,
	"user_report":   config.CategoryFeedback,
	"transaction":   config.CategoryTransaction,
	"session":       config.CategorySession,
	"client_report": config.CategoryClientReport,
}

// ValidateEnvelopeCategories checks every framed item in raw against an active
// set of allowed canonical envelope categories before payload decoding.
//
// A nil allowed map means no category restriction is active (legacy allow-all)
// and returns nil. A non-nil empty map is an explicit deny-all policy and
// refuses every envelope, including 0-item envelopes, with ErrCategoryDisallowed.
// Every key in a non-nil allowed map must be a canonical category from
// config.IsValidEnvelopeCategory; invalid keys fail closed with an error.
func ValidateEnvelopeCategories(raw *RawEnvelope, allowed map[string]struct{}, limits EnvelopeLimits) error {
	if allowed == nil {
		return nil
	}
	if err := validateAllowedCategoryMap(allowed); err != nil {
		return err
	}
	if len(allowed) == 0 {
		return ErrCategoryDisallowed
	}
	if raw == nil {
		return fmt.Errorf("%w: empty envelope", ErrInvalidEnvelope)
	}

	_, allowEvent := allowed[config.CategoryEvent]
	_, allowFeedback := allowed[config.CategoryFeedback]
	needEventPayloadCheck := false

	// Phase 1: check every item header before scanning or parsing any payload.
	for _, item := range raw.Items {
		itemType := strings.ToLower(strings.TrimSpace(item.Header.Type))
		if itemType == "" {
			return fmt.Errorf("%w: missing item type", ErrCategoryDisallowed)
		}
		if itemType == "event" {
			if !allowEvent && !allowFeedback {
				return fmt.Errorf("%w: %q", ErrCategoryDisallowed, config.CategoryEvent)
			}
			if allowEvent != allowFeedback {
				needEventPayloadCheck = true
			}
			continue
		}

		category, known := wireItemHeaderCategories[itemType]
		if !known {
			return fmt.Errorf("%w: unknown item type %q", ErrCategoryDisallowed, itemType)
		}
		if _, ok := allowed[category]; !ok {
			return fmt.Errorf("%w: %q", ErrCategoryDisallowed, category)
		}
	}

	if !needEventPayloadCheck {
		return nil
	}

	// Phase 2: when exactly one of event or feedback is allowed, classify wire
	// "event" payloads under the envelope JSON shape bounds before any item is
	// decoded.
	shape := limits.withDefaults().jsonShape()
	jsonNodes := 0
	for _, item := range raw.Items {
		if strings.ToLower(strings.TrimSpace(item.Header.Type)) != "event" {
			continue
		}
		var err error
		jsonNodes, err = scanJSONShape(item.Payload, shape, jsonNodes)
		if err != nil {
			return err
		}
		category, err := classifyEventItemPayload(item.Payload)
		if err != nil {
			return err
		}
		if _, ok := allowed[category]; !ok {
			return fmt.Errorf("%w: %q", ErrCategoryDisallowed, category)
		}
	}

	return nil
}

func validateAllowedCategoryMap(allowed map[string]struct{}) error {
	for category := range allowed {
		if !config.IsValidEnvelopeCategory(category) {
			return fmt.Errorf("invalid allowed envelope category %q", category)
		}
	}
	return nil
}

func classifyEventItemPayload(payload []byte) (string, error) {
	var object map[string]json.RawMessage
	if err := json.Unmarshal(payload, &object); err != nil {
		return "", fmt.Errorf("%w: event payload: %v", ErrInvalidEnvelope, err)
	}
	if object == nil {
		return "", fmt.Errorf("%w: event payload: expected JSON object", ErrInvalidEnvelope)
	}
	if isFeedbackEventPayload(payload) {
		return config.CategoryFeedback, nil
	}
	return config.CategoryEvent, nil
}
