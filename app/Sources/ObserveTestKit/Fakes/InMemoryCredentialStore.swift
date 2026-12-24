// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import os

/// Thread-safe in-memory ``CredentialStore`` for deterministic unit and store tests without
/// touching the system Keychain.
public final class InMemoryCredentialStore: CredentialStore, Sendable {
    private struct StoreState: Sendable {
        var credentialsByProfileID: [String: ServerCredentials] = [:]
        var savedProfileIDs: [String] = []
        var deletedProfileIDs: [String] = []
        var saveError: CredentialStoreError?
        var loadError: CredentialStoreError?
        var deleteError: CredentialStoreError?
    }

    private let state: OSAllocatedUnfairLock<StoreState>

    public init(initialCredentials: [String: ServerCredentials] = [:]) {
        self.state = OSAllocatedUnfairLock(
            initialState: StoreState(credentialsByProfileID: initialCredentials)
        )
    }

    public var storedProfileIDs: [String] {
        state.withLock { Array($0.credentialsByProfileID.keys).sorted() }
    }

    public var savedProfileIDs: [String] {
        state.withLock { $0.savedProfileIDs }
    }

    public var deletedProfileIDs: [String] {
        state.withLock { $0.deletedProfileIDs }
    }

    public func setSaveError(_ error: CredentialStoreError?) {
        state.withLock { $0.saveError = error }
    }

    public func setLoadError(_ error: CredentialStoreError?) {
        state.withLock { $0.loadError = error }
    }

    public func setDeleteError(_ error: CredentialStoreError?) {
        state.withLock { $0.deleteError = error }
    }

    public func saveCredentials(_ credentials: ServerCredentials, forProfileID profileID: String) throws {
        let trimmedID = profileID.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmedID.isEmpty else {
            throw CredentialStoreError.invalidProfileID
        }
        let trimmedToken = credentials.token.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmedToken.isEmpty else {
            throw CredentialStoreError.invalidToken
        }

        try state.withLock { current in
            if let saveError = current.saveError {
                throw saveError
            }
            current.credentialsByProfileID[trimmedID] = ServerCredentials(
                token: trimmedToken,
                pinnedFingerprint: credentials.pinnedFingerprint
            )
            current.savedProfileIDs.append(trimmedID)
        }
    }

    public func loadCredentials(forProfileID profileID: String) throws -> ServerCredentials? {
        let trimmedID = profileID.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmedID.isEmpty else {
            throw CredentialStoreError.invalidProfileID
        }
        return try state.withLock { current in
            if let loadError = current.loadError {
                throw loadError
            }
            return current.credentialsByProfileID[trimmedID]
        }
    }

    public func deleteCredentials(forProfileID profileID: String) throws {
        let trimmedID = profileID.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmedID.isEmpty else {
            throw CredentialStoreError.invalidProfileID
        }
        try state.withLock { current in
            if let deleteError = current.deleteError {
                throw deleteError
            }
            current.credentialsByProfileID.removeValue(forKey: trimmedID)
            current.deletedProfileIDs.append(trimmedID)
        }
    }
}
