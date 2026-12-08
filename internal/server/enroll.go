// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import "time"

const defaultEnrollCodeTTL = 5 * time.Minute

func (s *Server) effectiveCertFingerprint() string {
	if s.configuredCertFingerprint != "" {
		return s.configuredCertFingerprint
	}
	return s.tlsCertFingerprint
}
