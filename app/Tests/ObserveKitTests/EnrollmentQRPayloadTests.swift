// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import Testing

@Suite("EnrollmentQRPayload")
struct EnrollmentQRPayloadTests {
    private static let sampleFingerprint =
        "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

    @Test("Parses exact payload emitted by Go observe enroll --qr")
    func parsesRealGoCLIPayload() throws {
        // Matches Go's url.Values.Encode() alphabetical parameter ordering in cmd/observe/enroll.go.
        let rawPayload =
            "observe://enroll?code=minted-qr-code-value-123456"
            + "&fp=sha256%3A0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
            + "&url=https%3A%2F%2Fobserve.example.com%3A8443"

        let parsed = try EnrollmentQRPayload.parse(rawPayload)
        #expect(parsed.serverURL.absoluteString == "https://observe.example.com:8443")
        #expect(parsed.code == "minted-qr-code-value-123456")
        #expect(parsed.pinnedFingerprint?.canonicalString == Self.sampleFingerprint)
        #expect(parsed.label == nil)
        #expect(parsed.hostDisplay == "observe.example.com:8443")
        #expect(parsed.suggestedProfileName == "observe.example.com:8443")
    }

    @Test("Parses optional label, profile, trailing slash normalization, and uppercase fingerprint")
    func parsesOptionalLabelAndNormalizesValues() throws {
        let upperFingerprint = Self.sampleFingerprint.uppercased()
        let encodedFingerprint = upperFingerprint.addingPercentEncoding(withAllowedCharacters: .urlQueryAllowed) ?? ""
        let rawWithLabel =
            "OBSERVE://ENROLL?url=https%3A%2F%2FObserve.LHR%3A8081%2F%2F"
            + "&code=7QK4-M2PD-X9VT&fp=\(encodedFingerprint)&label=prod"

        let parsed = try EnrollmentQRPayload.parse(rawWithLabel)
        #expect(parsed.serverURL.absoluteString == "https://observe.lhr:8081")
        #expect(parsed.code == "7QK4-M2PD-X9VT")
        #expect(parsed.pinnedFingerprint?.canonicalString == Self.sampleFingerprint)
        #expect(parsed.label == "prod")
        #expect(parsed.suggestedProfileName == "prod")

        let rawWithProfile =
            "observe://enroll?url=https%3A%2F%2Fobserve.lhr%3A8081&code=7QK4-M2PD-X9VT&profile=staging"
        let parsedProfile = try EnrollmentQRPayload.parse(rawWithProfile)
        #expect(parsedProfile.label == "staging")
        #expect(parsedProfile.pinnedFingerprint == nil)
    }

    @Test("Rejects unpinned HTTP payload even when fp is omitted")
    func rejectsUnpinnedHTTPPayload() {
        // Enrolment requires HTTPS whether or not the payload pins a
        // fingerprint: the claim carries the single-use code and returns a
        // long-lived device bearer token, so over http an on-path observer
        // learns both and an active attacker can race the claim.
        #expect(throws: EnrollmentQRPayloadError.invalidServerURL(.insecureSchemeForEnrollment)) {
            try EnrollmentQRPayload.parse("observe://enroll?code=lan-code-99&url=http%3A%2F%2F100.64.0.10%3A8081")
        }
    }

    @Test("Rejects cleartext enrolment payloads for loopback and LAN hosts alike")
    func rejectsCleartextEnrolmentHosts() {
        for rawURL in [
            "http%3A%2F%2F127.0.0.1%3A8081",
            "http%3A%2F%2Flocalhost%3A8081",
            "http%3A%2F%2F192.168.1.50%3A8081",
            "http%3A%2F%2Fobserve.example.com",
        ] {
            #expect(throws: EnrollmentQRPayloadError.invalidServerURL(.insecureSchemeForEnrollment)) {
                try EnrollmentQRPayload.parse("observe://enroll?url=\(rawURL)&code=abc")
            }
        }
    }

    @Test("Redacts single-use code in description and debugDescription")
    func redactsSingleUseCode() throws {
        let secretCode = "super-secret-single-use-code-42"
        let rawPayload =
            "observe://enroll?url=https%3A%2F%2Fobserve.lhr%3A8081&code=\(secretCode)"
            + "&fp=sha256%3A0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

        let parsed = try EnrollmentQRPayload.parse(rawPayload)
        #expect(!parsed.description.contains(secretCode))
        #expect(!parsed.debugDescription.contains(secretCode))
        #expect(parsed.description.contains("<redacted>"))
    }

    @Test("Rejects empty and foreign QR payloads")
    func rejectsForeignPayloads() {
        #expect(throws: EnrollmentQRPayloadError.emptyPayload) {
            try EnrollmentQRPayload.parse("   \n\t  ")
        }

        let foreignPayloads = [
            "https://observe.example.com/enroll?code=abc",
            "otpauth://totp/Observe:user?secret=JBSWY3DPEHPK3PXP",
            "WIFI:T:WPA;S:StudioNet;P:password;;",
            "observe://other?url=https%3A%2F%2Fobserve.lhr&code=abc",
            "not a url at all",
        ]
        for foreign in foreignPayloads {
            #expect(throws: EnrollmentQRPayloadError.foreignPayload) {
                try EnrollmentQRPayload.parse(foreign)
            }
        }
    }

    @Test("Rejects malformed URIs, unknown query parameters, and duplicate keys")
    func rejectsMalformedURIsAndExtraParams() {
        let malformedCases = [
            "observe://enroll/extra?url=https%3A%2F%2Fobserve.lhr&code=abc",
            "observe://user@enroll?url=https%3A%2F%2Fobserve.lhr&code=abc",
            "observe://enroll:8080?url=https%3A%2F%2Fobserve.lhr&code=abc",
            "observe://enroll?url=https%3A%2F%2Fobserve.lhr&code=abc#fragment",
            "observe://enroll?url=https%3A%2F%2Fobserve.lhr&code=abc&unknown=1",
            "observe://enroll?url=https%3A%2F%2Fobserve.lhr&url=https%3A%2F%2Fother.lhr&code=abc",
            "observe://enroll?url=https%3A%2F%2Fobserve.lhr&code=abc&label=a&profile=b",
            "observe://enroll?url=https%3A%2F%2Fobserve.lhr&code",
        ]
        for raw in malformedCases {
            do {
                _ = try EnrollmentQRPayload.parse(raw)
                Issue.record("Expected malformed payload rejection for: \(raw)")
            } catch let error as EnrollmentQRPayloadError {
                if case .malformedPayload = error {
                    // Expected
                } else {
                    Issue.record("Unexpected error \(error) for: \(raw)")
                }
            } catch {
                Issue.record("Unexpected error type \(error) for: \(raw)")
            }
        }
    }

    @Test("Rejects missing required fields")
    func rejectsMissingRequiredFields() {
        #expect(throws: EnrollmentQRPayloadError.missingServerURL) {
            try EnrollmentQRPayload.parse("observe://enroll?code=abc123")
        }
        #expect(throws: EnrollmentQRPayloadError.missingServerURL) {
            try EnrollmentQRPayload.parse("observe://enroll?url=&code=abc123")
        }
        #expect(throws: EnrollmentQRPayloadError.missingCode) {
            try EnrollmentQRPayload.parse("observe://enroll?url=https%3A%2F%2Fobserve.lhr")
        }
        #expect(throws: EnrollmentQRPayloadError.missingCode) {
            try EnrollmentQRPayload.parse("observe://enroll?url=https%3A%2F%2Fobserve.lhr&code=%20%20")
        }
    }

    @Test("Rejects insecure and invalid server URLs including HTTP with pinned fingerprint")
    func rejectsInsecureAndInvalidURLs() {
        // HTTP combined with a pinned TLS certificate fingerprint must be rejected.
        #expect(throws: EnrollmentQRPayloadError.invalidServerURL(.insecureSchemeForPinning)) {
            try EnrollmentQRPayload.parse(
                "observe://enroll?url=http%3A%2F%2Fobserve.lhr%3A8081&code=abc"
                    + "&fp=sha256%3A0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
            )
        }

        // Unsupported schemes (ftp, javascript, file).
        #expect(throws: EnrollmentQRPayloadError.invalidServerURL(.unsupportedScheme("ftp"))) {
            try EnrollmentQRPayload.parse("observe://enroll?url=ftp%3A%2F%2Fobserve.lhr&code=abc")
        }
        #expect(throws: EnrollmentQRPayloadError.invalidServerURL(.unsupportedScheme("javascript"))) {
            try EnrollmentQRPayload.parse("observe://enroll?url=javascript%3Aalert(1)&code=abc")
        }

        // Embedded credentials, query strings, fragments, and missing host.
        #expect(throws: EnrollmentQRPayloadError.invalidServerURL(.embeddedCredentialsNotAllowed)) {
            try EnrollmentQRPayload.parse(
                "observe://enroll?url=https%3A%2F%2Fuser%3Apass%40observe.lhr&code=abc"
            )
        }
        #expect(throws: EnrollmentQRPayloadError.invalidServerURL(.queryOrFragmentNotAllowed)) {
            try EnrollmentQRPayload.parse(
                "observe://enroll?url=https%3A%2F%2Fobserve.lhr%3Ffoo%3Dbar&code=abc"
            )
        }
        #expect(throws: EnrollmentQRPayloadError.invalidServerURL(.queryOrFragmentNotAllowed)) {
            try EnrollmentQRPayload.parse(
                "observe://enroll?url=https%3A%2F%2Fobserve.lhr%23frag&code=abc"
            )
        }
        #expect(throws: EnrollmentQRPayloadError.invalidServerURL(.missingHost)) {
            try EnrollmentQRPayload.parse("observe://enroll?url=https%3A%2F%2F&code=abc")
        }
    }

    @Test("Rejects invalid certificate fingerprints and blank labels")
    func rejectsInvalidFingerprintsAndLabels() {
        let badFingerprints = [
            "observe://enroll?url=https%3A%2F%2Fobserve.lhr&code=abc&fp=",
            "observe://enroll?url=https%3A%2F%2Fobserve.lhr&code=abc&fp=sha256%3Anot-hex",
            "observe://enroll?url=https%3A%2F%2Fobserve.lhr&code=abc&fp=sha256%3A01234567",
            "observe://enroll?url=https%3A%2F%2Fobserve.lhr&code=abc&fp=md5%3A0123456789abcdef0123456789abcdef",
        ]
        for raw in badFingerprints {
            do {
                _ = try EnrollmentQRPayload.parse(raw)
                Issue.record("Expected invalidFingerprint for: \(raw)")
            } catch let error as EnrollmentQRPayloadError {
                if case .invalidFingerprint = error {
                    // Expected
                } else {
                    Issue.record("Unexpected error \(error) for: \(raw)")
                }
            } catch {
                Issue.record("Unexpected error type \(error) for: \(raw)")
            }
        }

        do {
            _ = try EnrollmentQRPayload.parse(
                "observe://enroll?url=https%3A%2F%2Fobserve.lhr&code=abc&label=%20%20"
            )
            Issue.record("Expected invalidLabel error")
        } catch let error as EnrollmentQRPayloadError {
            if case .invalidLabel = error {
                // Expected
            } else {
                Issue.record("Unexpected error \(error)")
            }
        } catch {
            Issue.record("Unexpected error type \(error)")
        }
    }
}
