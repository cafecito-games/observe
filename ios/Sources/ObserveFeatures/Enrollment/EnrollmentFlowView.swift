// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import SwiftUI

/// Top-level enrolment flow coordinating the QR scanner, manual entry fallback, and confirmation
/// screens through a single ``EnrollmentStore``.
@MainActor
public struct EnrollmentFlowView: View {
    @State private var store: EnrollmentStore
    private let bannerGuidance: ObserveErrorGuidance?
    private let onCancel: (() -> Void)?
    private let onComplete: (EnrolledServerSummary) -> Void

    public init(
        store: EnrollmentStore,
        bannerGuidance: ObserveErrorGuidance? = nil,
        onCancel: (() -> Void)? = nil,
        onComplete: @escaping (EnrolledServerSummary) -> Void = { _ in }
    ) {
        self._store = State(wrappedValue: store)
        self.bannerGuidance = bannerGuidance
        self.onCancel = onCancel
        self.onComplete = onComplete
    }

    public var body: some View {
        Group {
            switch store.step {
            case .scanner:
                EnrollmentScannerView(
                    store: store,
                    bannerGuidance: bannerGuidance,
                    onCancel: onCancel
                )
            case .linkConfirmation:
                EnrollmentLinkConfirmationView(
                    store: store,
                    bannerGuidance: bannerGuidance,
                    onCancel: onCancel
                )
            case .manualEntry:
                ManualEnrollView(store: store)
            case .confirmed(let summary):
                EnrollDoneView(
                    summary: summary,
                    onStartTriaging: {
                        onComplete(summary)
                    },
                    onAddAnotherServer: {
                        store.startAddingAnotherServer()
                    }
                )
            }
        }
        .task {
            await store.onAppear()
        }
        .task(id: store.step) {
            if store.step == .scanner {
                await store.resolveCameraAuthorization()
            }
        }
    }
}
