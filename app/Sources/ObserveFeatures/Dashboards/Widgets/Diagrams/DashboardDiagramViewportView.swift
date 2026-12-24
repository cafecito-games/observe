// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveUI
import SwiftUI

/// Interactive zoom and pan container for local Mermaid diagrams.
///
/// Supports pinch-to-zoom (`0.5x`–`3.0x`), drag-to-pan, double-tap fit reset, and explicit
/// `−` / `Fit` / `+` toolbar buttons. In `.glance` mode or non-interactive previews, locks to
/// automatic fit-to-bounds without gesture interference.
@MainActor
public struct DashboardDiagramViewportView<Content: View>: View {
    public static var minScale: CGFloat { 0.5 }
    public static var maxScale: CGFloat { 3.0 }

    public let contentSize: CGSize
    public let isInteractive: Bool
    @ViewBuilder public let content: () -> Content

    @State private var userScale: CGFloat = 1.0
    @State private var activePinchScale: CGFloat = 1.0
    @State private var offset: CGSize = .zero
    @State private var activeDragOffset: CGSize = .zero

    public init(
        contentSize: CGSize,
        isInteractive: Bool = true,
        @ViewBuilder content: @escaping () -> Content
    ) {
        self.contentSize = contentSize
        self.isInteractive = isInteractive
        self.content = content
    }

    public var body: some View {
        GeometryReader { geometry in
            let fitScale = Self.computeFitScale(contentSize: contentSize, viewportSize: geometry.size)
            let effectiveScale =
                isInteractive
                ? clampScale(userScale * activePinchScale) * fitScale
                : fitScale
            let totalOffset =
                isInteractive
                ? CGSize(
                    width: offset.width + activeDragOffset.width,
                    height: offset.height + activeDragOffset.height
                )
                : .zero

            ZStack(alignment: .bottomTrailing) {
                content()
                    .scaleEffect(effectiveScale)
                    .offset(totalOffset)
                    .frame(width: geometry.size.width, height: geometry.size.height)
                    .contentShape(Rectangle())
                    .gesture(isInteractive ? combinedGesture : nil)
                    .onTapGesture(count: 2) {
                        guard isInteractive else { return }
                        resetViewport()
                    }

                if isInteractive {
                    zoomToolbar
                        .padding(ObserveSpacing.xs)
                }
            }
            .clipped()
        }
    }

    private var combinedGesture: some Gesture {
        let drag = DragGesture(minimumDistance: 6)
            .onChanged { value in
                activeDragOffset = value.translation
            }
            .onEnded { value in
                offset = CGSize(
                    width: offset.width + value.translation.width,
                    height: offset.height + value.translation.height
                )
                activeDragOffset = .zero
            }

        let magnify = MagnifyGesture()
            .onChanged { value in
                activePinchScale = value.magnification
            }
            .onEnded { value in
                userScale = clampScale(userScale * value.magnification)
                activePinchScale = 1.0
            }

        return SimultaneousGesture(drag, magnify)
    }

    private var zoomToolbar: some View {
        HStack(spacing: ObserveSpacing.xxs) {
            Button {
                userScale = clampScale(userScale - 0.25)
            } label: {
                Image(systemName: "minus")
                    .frame(width: 24, height: 24)
            }
            .accessibilityLabel("Zoom out")
            .disabled(userScale <= Self.minScale + 0.01)

            Button("Fit") {
                resetViewport()
            }
            .font(ObserveTypography.microLabel)
            .padding(.horizontal, ObserveSpacing.xs)
            .accessibilityLabel("Fit diagram to view")

            Button {
                userScale = clampScale(userScale + 0.25)
            } label: {
                Image(systemName: "plus")
                    .frame(width: 24, height: 24)
            }
            .accessibilityLabel("Zoom in")
            .disabled(userScale >= Self.maxScale - 0.01)
        }
        .foregroundStyle(ObserveColors.textPrimary)
        .padding(.horizontal, ObserveSpacing.xs)
        .padding(.vertical, 2)
        .background(ObserveColors.surfaceElevated.opacity(0.92), in: Capsule())
        .overlay(Capsule().stroke(ObserveColors.borderDefault, lineWidth: 1))
        .buttonStyle(.plain)
    }

    /// Computes the automatic fit scale that fits `contentSize` cleanly inside `viewportSize`
    /// without an arbitrary lower floor that would clip large diagrams in compact previews.
    public static func computeFitScale(contentSize: CGSize, viewportSize: CGSize) -> CGFloat {
        guard contentSize.width > 0, contentSize.height > 0,
            viewportSize.width > 0, viewportSize.height > 0
        else {
            return 1.0
        }
        let availableWidth = max(1, viewportSize.width - 12)
        let availableHeight = max(1, viewportSize.height - 12)
        let widthRatio = availableWidth / contentSize.width
        let heightRatio = availableHeight / contentSize.height
        let ratio = min(widthRatio, heightRatio)
        guard ratio.isFinite, ratio > 0 else {
            return 1.0
        }
        return min(1.0, ratio)
    }

    private func clampScale(_ scale: CGFloat) -> CGFloat {
        min(Self.maxScale, max(Self.minScale, scale))
    }

    private func resetViewport() {
        userScale = 1.0
        activePinchScale = 1.0
        offset = .zero
        activeDragOffset = .zero
    }
}
