import SwiftUI

/// iPhone Duo support for the full-screen players.
///
/// When the phone is partially open (folded like a laptop or a book), the
/// fold is an active "division" reserved region. The players then put the
/// video on one side of the fold and Bowtie's controls on the other, so
/// neither is bent across it. On the outer display the front camera is an
/// "occlusion" region; with the status bar hidden it can sit over the
/// player chrome, so the chrome is inset away from it.
///
/// Both come from `GeometryProxy.reservedRegions`, which needs the iOS 27.1
/// SDK and runtime. Elsewhere `FoldLayout` is never made and the players
/// lay out exactly as before.
struct FoldLayout: Equatable, Sendable {
    /// The fold, in the reading view's (safe-area) coordinates.
    var fold: CGRect?
    /// Insets that keep content off the camera on the outer display.
    var occlusion: EdgeInsets
    /// The reading view's safe-area insets, to place video that ignores them.
    var safeArea: EdgeInsets

    /// A fold wider than tall splits top/bottom (laptop); otherwise left/right (book).
    var foldIsHorizontal: Bool {
        guard let fold else { return false }
        return fold.width >= fold.height
    }

    /// Smallest side, in points, worth putting video or controls in.
    static let minimumPane: CGFloat = 140

    static func read(_ proxy: GeometryProxy) -> FoldLayout? {
        // Reserved regions are in the iOS 27.1 SDK. Swift 6.4 first shipped
        // with Xcode 27.0, so this excludes every Xcode 26 and older (such as
        // the GitHub CI runner's); only Xcode 27.0 itself can't build it.
        #if compiler(>=6.4)
        guard #available(iOS 27.1, *) else { return nil }
        let size = proxy.size
        var fold: CGRect?
        if let region = proxy.reservedRegions(kind: .division).first(where: { $0.isActive }) {
            let frame = region.frame
            let splits = frame.width >= frame.height
                ? frame.minY >= minimumPane && size.height - frame.maxY >= minimumPane
                : frame.minX >= minimumPane && size.width - frame.maxX >= minimumPane
            if splits, !frame.isEmpty {
                fold = frame
            }
        }
        var occlusion = EdgeInsets()
        // The camera's `margins` come back zero, so inset from the edge the
        // camera's frame is nearest, just far enough to clear it. With the
        // status bar showing, the camera sits in the safe area and no region
        // overlaps the view.
        let bounds = CGRect(origin: .zero, size: size)
        for region in proxy.reservedRegions(kind: .occlusion) where region.isActive {
            let frame = region.frame.intersection(bounds)
            guard !frame.isNull, !frame.isEmpty else { continue }
            let distances: [(Edge, CGFloat)] = [
                (.top, frame.minY),
                (.leading, frame.minX),
                (.bottom, size.height - frame.maxY),
                (.trailing, size.width - frame.maxX),
            ]
            guard let nearest = distances.min(by: { $0.1 < $1.1 }) else { continue }
            switch nearest.0 {
            case .top: occlusion.top = max(occlusion.top, frame.maxY)
            case .leading: occlusion.leading = max(occlusion.leading, frame.maxX)
            case .bottom: occlusion.bottom = max(occlusion.bottom, size.height - frame.minY)
            case .trailing: occlusion.trailing = max(occlusion.trailing, size.width - frame.minX)
            }
        }
        if fold == nil, occlusion == EdgeInsets() {
            return nil
        }
        return FoldLayout(fold: fold, occlusion: occlusion, safeArea: proxy.safeAreaInsets)
        #else
        return nil
        #endif
    }
}

extension View {
    /// Keeps `layout` up to date with this view's fold and camera regions.
    /// Apply to a view laid out in the safe area that fills the screen.
    func readsFoldLayout(_ layout: Binding<FoldLayout?>) -> some View {
        onGeometryChange(for: FoldLayout?.self) { proxy in
            FoldLayout.read(proxy)
        } action: { newValue in
            layout.wrappedValue = newValue
        }
    }

    /// For the video surface, which ignores the safe area: with the phone
    /// partially open it takes only the side of the fold before it (top or
    /// leading). The modifier chain is the same in every posture, so the
    /// player view controller survives folding and unfolding.
    func foldVideoFrame(_ layout: FoldLayout?) -> some View {
        var width: CGFloat?
        var height: CGFloat?
        if let layout, let fold = layout.fold {
            if layout.foldIsHorizontal {
                height = fold.minY + layout.safeArea.top
            } else {
                width = fold.minX + layout.safeArea.leading
            }
        }
        return frame(width: width, height: height)
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
    }

    /// For a single-column screen (Connect, Sign in): with the phone
    /// partially open like a book, the column moves to the leading side of
    /// the fold instead of straddling it. Read the layout from a view
    /// outside this one (it changes this view's frame).
    func foldLeadingPane(_ layout: FoldLayout?) -> some View {
        var width: CGFloat?
        if let layout, let fold = layout.fold, !layout.foldIsHorizontal {
            width = fold.minX
        }
        return frame(width: width)
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .leading)
    }

    /// For overlays that belong over the video (a loading spinner), laid out
    /// in the safe area: centred on the video's side of the fold.
    func foldVideoPane(_ layout: FoldLayout?) -> some View {
        var width: CGFloat?
        var height: CGFloat?
        if let layout, let fold = layout.fold {
            if layout.foldIsHorizontal {
                height = fold.minY
            } else {
                width = fold.minX
            }
        }
        // Centred in the pane; the whole view when there's no fold.
        return frame(maxWidth: width ?? .infinity, maxHeight: height ?? .infinity)
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
    }

    /// For player chrome laid out in the safe area: past the fold when the
    /// phone is partially open, and clear of the camera on the outer display.
    func foldChromePadding(_ layout: FoldLayout?) -> some View {
        var insets = layout?.occlusion ?? EdgeInsets()
        if let layout, let fold = layout.fold {
            if layout.foldIsHorizontal {
                insets.top = max(insets.top, fold.maxY)
            } else {
                insets.leading = max(insets.leading, fold.maxX)
            }
        }
        return padding(insets)
    }
}

/// "Done" for a sheet's toolbar. In a horizontal bar it reads "Done", as
/// before. On iPhone Duo, sheet bars can run vertically down the side of the
/// display, where items show as icons (title-only items go missing), so
/// there it's an X.
struct DoneToolbarButton: View {
    let action: () -> Void

    /// Whole environment, because `toolbarVerticalEdge` only exists in the
    /// iOS 27.1 SDK and a key path to it can't be named below that.
    @Environment(\.self) private var environment

    var body: some View {
        Button(action: action) {
            Label("Done", systemImage: "xmark")
                .labelStyle(DoneLabelStyle(isVertical: isInVerticalBar))
        }
        .tint(Theme.amber)
        .accessibilityLabel("Done")
    }

    private var isInVerticalBar: Bool {
        #if compiler(>=6.4)
        if #available(iOS 27.1, *) {
            return environment.toolbarVerticalEdge != nil
        }
        #endif
        return false
    }
}

private struct DoneLabelStyle: LabelStyle {
    let isVertical: Bool

    func makeBody(configuration: Configuration) -> some View {
        if isVertical {
            configuration.icon
        } else {
            configuration.title
        }
    }
}
