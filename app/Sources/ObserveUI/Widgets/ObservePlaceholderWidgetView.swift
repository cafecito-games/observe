// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import SwiftUI

/// Static metadata and copy contract for the Observe placeholder widget.
public enum ObservePlaceholderWidgetDescriptor: Sendable {
    public static let kind = "games.cafecito.observe.placeholder"
    public static let displayName = "Observe"
    public static let description =
        "Pin a live metric from your dashboards. Metric widgets arrive in a future update."
    public static let eyebrow = "OBSERVE"
    public static let title = "Metric monitoring"
    public static let subtitle = "Arrives in a future update"
    public static let mediumPanelCaption = "Your pinned metric will appear here"
    public static let symbolName = "chart.line.uptrend.xyaxis"
    public static let openURLString = "observe://open"

    /// Deep link opened when tapping the placeholder widget.
    public static var openURL: URL {
        guard let url = URL(string: openURLString) else {
            preconditionFailure("Invalid Observe widget open URL: \(openURLString)")
        }
        return url
    }

    /// Returns true when `url` is the `observe://open` widget launch route.
    public static func isOpenURL(_ url: URL) -> Bool {
        guard url.scheme?.lowercased() == "observe",
            url.host?.lowercased() == "open",
            url.path.isEmpty || url.path == "/",
            url.query == nil,
            url.fragment == nil
        else {
            return false
        }
        return true
    }
}

/// Supported layout sizes for ``ObservePlaceholderWidgetContentView``.
public enum ObservePlaceholderWidgetSize: Sendable, Hashable, CaseIterable {
    case small
    case medium

    /// Standard WidgetKit canvas point dimensions for deterministic preview and screenshot rendering.
    public var canvasSize: CGSize {
        switch self {
        case .small:
            return CGSize(width: 170, height: 170)
        case .medium:
            return CGSize(width: 364, height: 170)
        }
    }
}

/// Rendering mode mirror of `WidgetKit.WidgetRenderingMode` enabling deterministic rendering
/// and unit testing across `.fullColor`, `.accented`, and `.vibrant` appearances without
/// coupling `ObserveUI` to `WidgetKit`.
public enum ObservePlaceholderWidgetRenderingMode: Sendable, Hashable, CaseIterable {
    case fullColor
    case accented
    case vibrant

    /// Whether the widget renders in desaturated accented or vibrant desktop/tinted mode.
    public var isDesaturated: Bool {
        switch self {
        case .fullColor:
            return false
        case .accented, .vibrant:
            return true
        }
    }
}

/// Fixed iOS-scale widget typography expressed through SwiftUI text styles so iOS honors
/// Dynamic Type while macOS renders identical point-size proportions (§5.1).
private enum ObservePlaceholderWidgetFonts {
    static let symbol = Font.system(size: 14, weight: .semibold)
    static let eyebrowTracking: CGFloat = 0.9

    #if os(macOS)
        static let eyebrow = Font.subheadline.weight(.semibold)
        static let title = Font.title3.weight(.semibold)
        static let subtitle = Font.callout
        static let panelCaption = Font.subheadline
    #else
        static let eyebrow = Font.caption2.weight(.semibold)
        static let title = Font.subheadline.weight(.semibold)
        static let subtitle = Font.caption
        static let panelCaption = Font.caption2
    #endif
}

/// Static decorative dashed sparkline path with no axes, grid ticks, or numbers (§5.2–§5.3).
public struct ObservePlaceholderGhostSparklineShape: Shape {
    /// Normalized `(x, y)` control vertices where `y = 0` is top and `y = 1` is bottom.
    public static let normalizedPoints: [CGPoint] = [
        CGPoint(x: 0.00, y: 0.78),
        CGPoint(x: 0.14, y: 0.54),
        CGPoint(x: 0.28, y: 0.64),
        CGPoint(x: 0.44, y: 0.26),
        CGPoint(x: 0.59, y: 0.46),
        CGPoint(x: 0.73, y: 0.66),
        CGPoint(x: 0.87, y: 0.22),
        CGPoint(x: 1.00, y: 0.34),
    ]

    public init() {}

    public func path(in rect: CGRect) -> Path {
        var path = Path()
        guard rect.width > 0, rect.height > 0 else {
            return path
        }

        let insetY: CGFloat = 2
        let usableHeight = max(rect.height - insetY * 2, 1)
        let points = Self.normalizedPoints.map { point in
            CGPoint(
                x: rect.minX + point.x * rect.width,
                y: rect.minY + insetY + point.y * usableHeight
            )
        }

        guard let first = points.first else {
            return path
        }
        path.move(to: first)

        for index in 1..<points.count {
            let previous = points[index - 1]
            let current = points[index]
            let midX = (previous.x + current.x) * 0.5
            path.addCurve(
                to: current,
                control1: CGPoint(x: midX, y: previous.y),
                control2: CGPoint(x: midX, y: current.y)
            )
        }

        return path
    }
}

/// Shared SwiftUI placeholder widget body for both `.systemSmall` and `.systemMedium` families
/// across iOS and macOS (§5.1–§5.3).
///
/// The widget extension supplies a `WidgetKit` modifier applying `.widgetAccentable()` to the
/// glyph and title while keeping `ObserveUI` free of a `WidgetKit` dependency.
public struct ObservePlaceholderWidgetContentView<AccentModifier: ViewModifier>: View {
    public let size: ObservePlaceholderWidgetSize
    public let renderingMode: ObservePlaceholderWidgetRenderingMode
    private let accentModifier: AccentModifier

    public init(
        size: ObservePlaceholderWidgetSize,
        renderingMode: ObservePlaceholderWidgetRenderingMode = .fullColor,
        accentModifier: AccentModifier
    ) {
        self.size = size
        self.renderingMode = renderingMode
        self.accentModifier = accentModifier
    }

    public var body: some View {
        Group {
            switch size {
            case .small:
                smallLayout
            case .medium:
                mediumLayout
            }
        }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(accessibilitySummary)
    }

    private var accessibilitySummary: String {
        switch size {
        case .small:
            return "\(ObservePlaceholderWidgetDescriptor.displayName). "
                + "\(ObservePlaceholderWidgetDescriptor.title). "
                + "\(ObservePlaceholderWidgetDescriptor.subtitle)."
        case .medium:
            return "\(ObservePlaceholderWidgetDescriptor.displayName). "
                + "\(ObservePlaceholderWidgetDescriptor.title). "
                + "\(ObservePlaceholderWidgetDescriptor.subtitle). "
                + "\(ObservePlaceholderWidgetDescriptor.mediumPanelCaption)."
        }
    }

    private var smallLayout: some View {
        VStack(alignment: .leading, spacing: 0) {
            brandHeader
            Spacer(minLength: ObserveSpacing.sm)
            ghostSparkline(height: 28, showGridlines: false)
            Spacer(minLength: ObserveSpacing.sm)
            titleAndSubtitle
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
    }

    private var mediumLayout: some View {
        HStack(alignment: .center, spacing: ObserveSpacing.lg) {
            VStack(alignment: .leading, spacing: 0) {
                brandHeader
                Spacer(minLength: ObserveSpacing.sm)
                titleAndSubtitle
            }
            .frame(width: 140, alignment: .leading)
            .frame(maxHeight: .infinity, alignment: .topLeading)

            mediumPreviewPanel
                .frame(maxWidth: .infinity, maxHeight: .infinity)
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .leading)
    }

    private var brandHeader: some View {
        HStack(spacing: ObserveSpacing.sm) {
            glyphTile
            Text(ObservePlaceholderWidgetDescriptor.eyebrow)
                .font(ObservePlaceholderWidgetFonts.eyebrow)
                .tracking(ObservePlaceholderWidgetFonts.eyebrowTracking)
                .foregroundStyle(eyebrowForegroundStyle)
                .lineLimit(1)
        }
    }

    private var glyphTile: some View {
        ZStack {
            if !renderingMode.isDesaturated {
                RoundedRectangle(cornerRadius: 8, style: .continuous)
                    .fill(ObserveColors.accentSurface)
            }
            Image(systemName: ObservePlaceholderWidgetDescriptor.symbolName)
                .font(ObservePlaceholderWidgetFonts.symbol)
                .modifier(accentModifier)
                .observeFullColorForeground(
                    isFullColor: !renderingMode.isDesaturated,
                    color: ObserveColors.accent
                )
        }
        .frame(width: 28, height: 28)
        .accessibilityHidden(true)
    }

    private var titleAndSubtitle: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xxs) {
            Text(ObservePlaceholderWidgetDescriptor.title)
                .font(ObservePlaceholderWidgetFonts.title)
                .lineLimit(1)
                .modifier(accentModifier)
                .observeFullColorForeground(
                    isFullColor: !renderingMode.isDesaturated,
                    color: ObserveColors.textPrimary
                )

            Text(ObservePlaceholderWidgetDescriptor.subtitle)
                .font(ObservePlaceholderWidgetFonts.subtitle)
                .foregroundStyle(subtitleForegroundStyle)
                .lineLimit(2)
                .fixedSize(horizontal: false, vertical: true)
        }
    }

    private var mediumPreviewPanel: some View {
        let panelShape = RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous)

        return VStack(alignment: .leading, spacing: ObserveSpacing.sm) {
            Spacer(minLength: 0)
            ghostSparkline(height: 48, showGridlines: true)
            Spacer(minLength: 0)
            Text(ObservePlaceholderWidgetDescriptor.mediumPanelCaption)
                .font(ObservePlaceholderWidgetFonts.panelCaption)
                .foregroundStyle(panelCaptionForegroundStyle)
                .lineLimit(2)
                .fixedSize(horizontal: false, vertical: true)
        }
        .padding(ObserveSpacing.md)
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .bottomLeading)
        .background {
            if renderingMode.isDesaturated {
                panelShape.fill(Color.primary.opacity(0.05))
            } else {
                panelShape.fill(ObserveColors.surfaceRecessed)
            }
        }
        .overlay {
            if renderingMode.isDesaturated {
                panelShape.strokeBorder(Color.secondary.opacity(0.28), lineWidth: 1)
            } else {
                panelShape.strokeBorder(ObserveColors.borderSubtle, lineWidth: 1)
            }
        }
    }

    private func ghostSparkline(height: CGFloat, showGridlines: Bool) -> some View {
        ZStack {
            if showGridlines {
                VStack(spacing: 0) {
                    gridline
                    Spacer(minLength: 0)
                    gridline
                    Spacer(minLength: 0)
                    gridline
                }
                .padding(.vertical, 6)
            }

            ObservePlaceholderGhostSparklineShape()
                .stroke(
                    sparklineStrokeStyle,
                    style: StrokeStyle(
                        lineWidth: 1.5,
                        lineCap: .round,
                        lineJoin: .round,
                        dash: [3, 3]
                    )
                )
        }
        .frame(maxWidth: .infinity)
        .frame(height: height)
        .accessibilityHidden(true)
    }

    private var gridline: some View {
        Rectangle()
            .fill(gridlineStyle)
            .frame(height: 1)
    }

    private var eyebrowForegroundStyle: AnyShapeStyle {
        if renderingMode.isDesaturated {
            return AnyShapeStyle(.secondary)
        }
        return AnyShapeStyle(ObserveColors.textTertiary)
    }

    private var subtitleForegroundStyle: AnyShapeStyle {
        if renderingMode.isDesaturated {
            return AnyShapeStyle(.secondary)
        }
        return AnyShapeStyle(ObserveColors.textSecondary)
    }

    private var sparklineStrokeStyle: AnyShapeStyle {
        if renderingMode.isDesaturated {
            return AnyShapeStyle(.secondary)
        }
        return AnyShapeStyle(ObserveColors.borderStrong)
    }

    private var gridlineStyle: AnyShapeStyle {
        if renderingMode.isDesaturated {
            return AnyShapeStyle(.tertiary)
        }
        return AnyShapeStyle(ObserveColors.chartGrid)
    }

    private var panelCaptionForegroundStyle: AnyShapeStyle {
        if renderingMode.isDesaturated {
            return AnyShapeStyle(.secondary)
        }
        return AnyShapeStyle(ObserveColors.textTertiary)
    }
}

extension ObservePlaceholderWidgetContentView where AccentModifier == EmptyModifier {
    public init(
        size: ObservePlaceholderWidgetSize,
        renderingMode: ObservePlaceholderWidgetRenderingMode = .fullColor
    ) {
        self.init(size: size, renderingMode: renderingMode, accentModifier: EmptyModifier())
    }
}

extension View {
    @ViewBuilder
    fileprivate func observeFullColorForeground(isFullColor: Bool, color: Color) -> some View {
        if isFullColor {
            self.foregroundStyle(color)
        } else {
            self
        }
    }
}
