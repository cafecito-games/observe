// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package protocol

import (
	"encoding/json"
	"strings"
)

var ipBearingKeys = map[string]struct{}{
	"ip_address":                              {},
	"user.ip_address":                         {},
	"client_ip":                               {},
	"client.address":                          {},
	"remote_addr":                             {},
	"request.env.remote_addr":                 {},
	"http_x_forwarded_for":                    {},
	"http_x_real_ip":                          {},
	"http_cf_connecting_ip":                   {},
	"http_true_client_ip":                     {},
	"http_client_ip":                          {},
	"http_forwarded":                          {},
	"x-forwarded-for":                         {},
	"x-real-ip":                               {},
	"cf-connecting-ip":                        {},
	"true-client-ip":                          {},
	"x-client-ip":                             {},
	"x-cluster-client-ip":                     {},
	"fastly-client-ip":                        {},
	"x-envoy-external-address":                {},
	"forwarded":                               {},
	"http.request.header.x-forwarded-for":     {},
	"http.request.header.x-real-ip":           {},
	"http.request.header.cf-connecting-ip":    {},
	"http.request.header.true-client-ip":      {},
	"http.request.header.x-client-ip":         {},
	"http.request.header.forwarded":           {},
	"http.request.header.x_forwarded_for":     {},
	"http.request.header.x_real_ip":           {},
	"http.request.header.cf_connecting_ip":    {},
	"http.request.header.true_client_ip":      {},
	"http.request.header.x_client_ip":         {},
	"http.request.header.x-cluster-client-ip": {},
}

// IsIPBearingKey reports whether a field, header, tag, or attribute key may hold a client IP.
func IsIPBearingKey(key string) bool {
	normalized := strings.ToLower(strings.TrimSpace(key))
	_, matched := ipBearingKeys[normalized]
	return matched
}

// ScrubJSON unmarshals a JSON object, recursively strips all IP-bearing fields
// (user.ip_address including "{{auto}}", request.env.REMOTE_ADDR, and IP-bearing
// request headers), and marshals the scrubbed JSON back.
func ScrubJSON(raw []byte) ([]byte, error) {
	var parsed any
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, err
	}
	scrubValue(parsed)
	return json.Marshal(parsed)
}

// ScrubMap recursively removes IP-bearing keys and headers from a decoded JSON object in place.
func ScrubMap(data map[string]any) {
	if data == nil {
		return
	}
	scrubMap(data)
}

// ScrubAttributes removes IP-bearing keys from decoded telemetry attribute maps in place.
func ScrubAttributes(attrs map[string]any) {
	if attrs == nil {
		return
	}
	scrubMap(attrs)
}

// ScrubStringMap removes IP-bearing keys from a string map (such as event or transaction tags).
func ScrubStringMap(tags map[string]string) {
	for key := range tags {
		if IsIPBearingKey(key) {
			delete(tags, key)
		}
	}
}

func scrubValue(value any) {
	switch typed := value.(type) {
	case map[string]any:
		scrubMap(typed)
	case []any:
		for _, element := range typed {
			scrubValue(element)
		}
	}
}

func scrubMap(object map[string]any) {
	for key, value := range object {
		lowerKey := strings.ToLower(strings.TrimSpace(key))
		if IsIPBearingKey(lowerKey) {
			delete(object, key)
			continue
		}

		switch lowerKey {
		case "request":
			if reqMap, ok := value.(map[string]any); ok {
				scrubRequestObject(reqMap)
				continue
			}
		case "headers":
			if headerSlice, ok := value.([]any); ok {
				object[key] = scrubHeaderPairs(headerSlice)
				continue
			}
		}

		scrubValue(value)
	}
}

func scrubRequestObject(req map[string]any) {
	for key, value := range req {
		lowerKey := strings.ToLower(strings.TrimSpace(key))
		if IsIPBearingKey(lowerKey) {
			delete(req, key)
			continue
		}
		if lowerKey == "headers" {
			if headerSlice, ok := value.([]any); ok {
				req[key] = scrubHeaderPairs(headerSlice)
				continue
			}
		}
		scrubValue(value)
	}
}

// scrubHeaderPairs filters Sentry header lists encoded as [["Header-Name", "value"], ...].
func scrubHeaderPairs(pairs []any) []any {
	filtered := make([]any, 0, len(pairs))
	for _, entry := range pairs {
		pair, ok := entry.([]any)
		if ok && len(pair) >= 1 {
			if headerName, isString := pair[0].(string); isString && IsIPBearingKey(headerName) {
				continue
			}
		}
		scrubValue(entry)
		filtered = append(filtered, entry)
	}
	return filtered
}
