// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package observe

import (
	"context"
	"errors"
	"time"
)

// DefaultCredentialRefreshLeeway is how far before ExpiresAt a cached
// IngestCredential is proactively refreshed.
const DefaultCredentialRefreshLeeway = 30 * time.Second

// IngestCredential holds a bearer token returned by a CredentialProvider.
// Token is the raw bearer value (without the "Bearer " prefix) sent as
// "Authorization: Bearer <Token>" and redacted from all SDK errors.
// ExpiresAt is optional for non-expiring rotatable keys; for short-lived
// signed tokens, set ExpiresAt so the SDK refreshes proactively before expiry.
type IngestCredential struct {
	Token     string
	ExpiresAt time.Time
}

// CredentialProvider supplies bearer credentials for signed or private
// ingestion. Implementations must be safe for concurrent use and honor ctx.
type CredentialProvider interface {
	Token(ctx context.Context) (IngestCredential, error)
}

// CredentialProviderFunc adapts a function to a CredentialProvider.
type CredentialProviderFunc func(ctx context.Context) (IngestCredential, error)

// Token calls f(ctx).
func (f CredentialProviderFunc) Token(ctx context.Context) (IngestCredential, error) {
	if f == nil {
		return IngestCredential{}, errors.New("observe: nil CredentialProviderFunc")
	}
	return f(ctx)
}
