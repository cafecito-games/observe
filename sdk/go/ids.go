// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package observe

import (
	"encoding/hex"
	"fmt"
	"io"
)

// randomHex returns numBytes of cryptographically random data as lowercase
// hexadecimal. A failure of the random source is always returned to the
// caller: the SDK never falls back to a weaker source and never emits a zero
// or predictable identifier.
func (c *Client) randomHex(numBytes int) (string, error) {
	buffer := make([]byte, numBytes)
	if _, err := io.ReadFull(c.config.randReader, buffer); err != nil {
		return "", fmt.Errorf("observe: read random identifier: %w", err)
	}
	// An all-zero identifier is indistinguishable from "absent" to the ingest
	// server, so it is refused rather than emitted.
	allZero := true
	for _, octet := range buffer {
		if octet != 0 {
			allZero = false
			break
		}
	}
	if allZero {
		return "", fmt.Errorf("observe: random source produced an all-zero identifier")
	}
	return hex.EncodeToString(buffer), nil
}
