// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package githubapp

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"
)

const (
	jwtIssuedAtDrift  = 60 * time.Second
	jwtLifetime       = 9 * time.Minute
	pkceVerifierBytes = 32
)

type jwtHeader struct {
	Algorithm string `json:"alg"`
	Type      string `json:"typ"`
}

type jwtClaims struct {
	IssuedAt  int64  `json:"iat"`
	ExpiresAt int64  `json:"exp"`
	Issuer    string `json:"iss"`
}

// SignAppJWT signs a short-lived RS256 JWT for GitHub App authentication using only
// the Go standard library.
func SignAppJWT(appID int64, privateKey *rsa.PrivateKey, now time.Time) (string, error) {
	if appID <= 0 {
		return "", errors.New("github app id must be positive")
	}
	if privateKey == nil {
		return "", errors.New("github app private key is required")
	}
	if now.IsZero() {
		now = time.Now().UTC()
	} else {
		now = now.UTC()
	}

	headerBytes, err := json.Marshal(jwtHeader{
		Algorithm: "RS256",
		Type:      "JWT",
	})
	if err != nil {
		return "", fmt.Errorf("marshal jwt header: %w", err)
	}

	claimsBytes, err := json.Marshal(jwtClaims{
		IssuedAt:  now.Add(-jwtIssuedAtDrift).Unix(),
		ExpiresAt: now.Add(jwtLifetime).Unix(),
		Issuer:    strconv.FormatInt(appID, 10),
	})
	if err != nil {
		return "", fmt.Errorf("marshal jwt claims: %w", err)
	}

	signingInput := base64.RawURLEncoding.EncodeToString(headerBytes) + "." +
		base64.RawURLEncoding.EncodeToString(claimsBytes)

	digest := sha256.Sum256([]byte(signingInput))
	signature, err := rsa.SignPKCS1v15(rand.Reader, privateKey, crypto.SHA256, digest[:])
	if err != nil {
		return "", fmt.Errorf("sign github app jwt: %w", err)
	}

	return signingInput + "." + base64.RawURLEncoding.EncodeToString(signature), nil
}

// GeneratePKCE mints a cryptographically random RFC 7636 PKCE verifier and its S256 challenge.
func GeneratePKCE() (verifier string, challenge string, err error) {
	randomBytes := make([]byte, pkceVerifierBytes)
	if _, err := rand.Read(randomBytes); err != nil {
		return "", "", fmt.Errorf("generate pkce verifier: %w", err)
	}
	verifier = base64.RawURLEncoding.EncodeToString(randomBytes)
	challenge = ComputePKCEChallenge(verifier)
	return verifier, challenge, nil
}

// ComputePKCEChallenge derives the S256 code_challenge for a PKCE code_verifier.
func ComputePKCEChallenge(verifier string) string {
	digest := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(digest[:])
}
