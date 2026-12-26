import AgentKit
import SwiftUI

// MARK: - Session header

/// The top of a conversation, in one row: who this is and what it is doing on the left, what it has
/// cost and filled in the middle, and the controls that change how it runs on the right.
///
/// When the pane is too narrow for all three, the metrics drop to a second line under the row
/// instead of squeezing the name (see `SessionHeaderLayout`).
struct SessionHeader: View {
    @Environment(\.appTheme) private var theme
    @EnvironmentObject private var model: AppModel
    let state: ChatState
    let session: Session?
    let setMode: (String) -> Void
    /// The daemon's model list, so the header can show a model's name rather than its id.
    @State private var models: [JSON] = []
    /// The metric whose breakdown popover is open, if any.
    @State private var panel: MetricPanel?

    var body: some View {
        SessionHeaderLayout(gap: AppSpacing.page, rowGap: AppSpacing.sm, identityMin: 150) {
            identity
            metrics
            controls
        }
        .padding(.horizontal, AppSpacing.page)
        .padding(.vertical, AppSpacing.lg)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(theme.text.opacity(0.04))
        .overlay(alignment: .bottom) { Rectangle().fill(theme.border).frame(height: 1) }
        .task { models = (try? await AppModel.shared.getJSON("/v1/models").list("models")) ?? [] }
    }

    // MARK: Identity

    /// Avatar, session name, then one quiet line: status, model and repository.
    private var identity: some View {
        HStack(spacing: AppSpacing.lg) {
            avatar
            VStack(alignment: .leading, spacing: 1) {
                HStack(spacing: AppSpacing.sm) {
                    Text(sessionName)
                        .font(AppFont.style(.callout).weight(.semibold))
                        .lineLimit(1).truncationMode(.middle)
                    roleChip
                }
                HStack(spacing: AppSpacing.sm) {
                    HStack(spacing: 4) {
                        Circle().fill(tone).frame(width: 6, height: 6)
                        Text(statusText)
                        if state.working { ChatSpinner(color: theme.muted, size: 8) }
                    }
                    .fixedSize()
                    if !detail.isEmpty {
                        Text("·")
                        Text(detail).lineLimit(1).truncationMode(.tail)
                    }
                }
                .font(AppFont.meta)
                .foregroundStyle(theme.muted)
            }
        }
        .help(sessionName + (detail.isEmpty ? "" : "\n\(detail)"))
    }

    private var sessionName: String {
        guard let s = session, !s.name.isEmpty else { return "Conversation" }
        return s.name
    }

    /// The projects. The model is its own control; git state lives on the session overview.
    private var detail: String { session.map { ProjectNames.joined($0.repos, titles: model.projectTitles) } ?? "" }

    /// The model by the name the model picker uses; the provider's name when no model is known yet.
    /// This is the model answering now, which the agent updates with every reply.
    private var modelLabel: String {
        let id = state.model.isEmpty ? (session?.model ?? "") : state.model
        if !id.isEmpty { return label(for: id) }
        return session?.tool.capitalized ?? ""
    }

    /// What the header says about the model. "Opus to plan, Sonnet to execute" is a pair, so it
    /// also says which one is answering now: Opus only plans while the session is in plan mode.
    private var modelDetail: String {
        guard let chosen = session?.model, chosen == "opusplan", !state.model.isEmpty else { return modelLabel }
        return "\(label(for: chosen)) · running \(modelLabel)"
    }

    private func label(for id: String) -> String {
        models.first { $0.str("id") == id }.map(ModelChoice.label) ?? id
    }

    private var statusText: String {
        if state.exited { return "Exited" }
        if !state.permissions.isEmpty { return "Waiting for you" }
        return state.working ? "Working" : "Ready"
    }

    private var tone: Color {
        if state.exited { return theme.muted }
        if !state.permissions.isEmpty { return theme.wait }
        return state.working ? theme.accent : theme.good
    }

    /// The agent's logo on a disc tinted by its state, so status reads at a glance.
    private var avatar: some View {
        ZStack {
            Circle().fill(LinearGradient(colors: [tone.opacity(0.85), tone.opacity(0.55)], startPoint: .top, endPoint: .bottom))
            if let logo = AgentLogo.image(for: session?.tool ?? "") {
                Image(nsImage: logo).renderingMode(.template).resizable().scaledToFit()
                    .frame(width: 14, height: 14).foregroundStyle(.white)
            } else {
                Image(systemName: "text.bubble.fill").font(AppFont.system(size: 11)).foregroundStyle(.white)
            }
        }
        .frame(width: 28, height: 28)
    }

    // MARK: Metrics

    /// Cost, tokens and context as one run of figures. Each opens a popover with its breakdown.
    private var metrics: some View {
        HStack(spacing: AppSpacing.xl) {
            metric(.cost, value: ChatFormat.cost(state.costUSD), help: "Cost of this conversation at list prices") {
                Text(ChatFormat.cost(state.costUSD))
            }
            if state.usage.total > 0 {
                metric(.tokens, value: ChatFormat.tokens(state.usage.total), help: "Tokens used in this conversation") {
                    Text("\(ChatFormat.tokens(state.usage.total)) tokens")
                }
            }
            contextMetric
        }
        .font(AppFont.label).monospacedDigit()
        .lineLimit(1)
        // The layout measures these at their ideal size, so they must never be offered less and
        // truncate ("92%…").
        .fixedSize()
    }

    private var contextMetric: some View {
        let used = state.context > 0 ? ChatFormat.contextFraction(used: state.context, window: state.contextWindow) : nil
        // Name what the percentage is of; the ring beside it shows how full the window is.
        let label = used.map { "\(Int(((1 - $0) * 100).rounded()))% context left" } ?? "Context —"
        let help = used == nil ? "Context window usage"
            : "\(ChatFormat.tokens(state.context)) of \(ChatFormat.tokens(state.contextWindow)) tokens in the context window"
        return metric(.context, value: label, help: help) {
            HStack(spacing: AppSpacing.sm) {
                if let used { ContextRing(fraction: used) }
                Text(label)
            }
        }
    }

    /// One tappable figure. `value` is what accessibility reads; `label` is what is drawn.
    private func metric<Label: View>(_ p: MetricPanel, value: String, help: String, @ViewBuilder label: () -> Label) -> some View {
        Button { panel = panel == p ? nil : p } label: { label().contentShape(Rectangle()) }
            .buttonStyle(.plain)
            .help(help)
            .accessibilityLabel(p.title)
            .accessibilityValue(value)
            .popover(isPresented: Binding(get: { panel == p }, set: { if !$0 { panel = nil } }), arrowEdge: .top) {
                breakdown(p)
            }
    }

    // MARK: Controls

    private var controls: some View {
        HStack(spacing: AppSpacing.sm) {
            PresenceFaces(viewers: model.viewers.viewers(sessionID: session?.id ?? ""))
            modelControl
            workControl
            chromeControl
            overviewControl
            if session?.isRestricted != true, !state.permissionMode.isEmpty {
                modeMenu
            } else if session?.isReadOnly == true {
                lockedPill("Read-only", symbol: "lock.fill", help: "This errand can read and run tests but cannot change files. The permission mode is fixed.")
            } else if session?.isWorkAgent == true {
                lockedPill("Set by work", symbol: "list.bullet.clipboard", help: "The work item sets how this agent asks for permission.")
            }
        }
    }

    /// The model this conversation runs on: a button that opens Change model, or a fixed label when the
    /// commission sets it.
    @ViewBuilder
    private var modelControl: some View {
        if !modelDetail.isEmpty {
            let pill = HeaderControl {
                HStack(spacing: 5) {
                    Image(systemName: "cpu")
                    Text(modelDetail).fontWeight(.medium).lineLimit(1).truncationMode(.tail).frame(maxWidth: 220)
                }
            }
            if let s = session, s.canChangeModel {
                Button { AppModel.shared.present(.changeModel(s.id)) } label: { pill }
                    .buttonStyle(.plain)
                    .help("Change the model this conversation uses")
                    .accessibilityLabel("Model")
                    .accessibilityValue(modelDetail)
            } else {
                pill
                    .help("The commission sets this agent's model")
                    .accessibilityElement(children: .combine)
                    .accessibilityLabel("Model")
                    .accessibilityValue(modelDetail)
            }
        }
    }

    /// A fixed label where the permission-mode menu would be.
    private func lockedPill(_ text: String, symbol: String, help: String) -> some View {
        HeaderControl {
            HStack(spacing: 5) {
                Image(systemName: symbol)
                Text(text).fontWeight(.medium)
            }
        }
        .help(help)
        .accessibilityElement(children: .combine)
        .accessibilityLabel(text)
    }

    /// Goes to the work item this session belongs to.
    @ViewBuilder
    private var workControl: some View {
        if let s = session, !s.workID.isEmpty {
            Button { AppModel.shared.openWork(s.workID) } label: {
                HeaderControl {
                    HStack(spacing: 5) {
                        Image(systemName: "list.bullet.clipboard")
                        Text(AppModel.shared.works.first { $0.id == s.workID }?.title ?? "Open work")
                            .fontWeight(.medium).lineLimit(1).truncationMode(.tail).frame(maxWidth: 180)
                    }
                }
            }
            .buttonStyle(.plain)
            .help("Open the commission this errand belongs to")
            .accessibilityLabel("Open work")
        }
    }

    /// Manager, Worker or Quick, next to the name.
    @ViewBuilder
    private var roleChip: some View {
        if let chip = session.flatMap({ WorkRole.chip($0.role) }) {
            Text(chip)
                .font(AppFont.style(.caption).weight(.semibold))
                .padding(.horizontal, 6).padding(.vertical, 1)
                .foregroundStyle(theme.accent)
                .background(theme.accent.opacity(0.15), in: Capsule())
                .fixedSize()
                .accessibilityLabel("Role: \(chip)")
        }
    }

    /// Opens the session overview: git status, pull requests, CI, worktree and this session's analytics.
    @ViewBuilder
    private var overviewControl: some View {
        if session != nil {
            Button { AppModel.shared.back() } label: {
                HeaderControl { Image(systemName: "rectangle.grid.1x2") }
            }
            .buttonStyle(.plain)
            .help(AppModel.shared.tip("Errand overview: git status, pull requests, CI, worktree and analytics", "back"))
            .accessibilityLabel("Errand overview")
        }
    }

    /// Claude in Chrome, Claude only. Switching restarts Claude on the same conversation.
    @ViewBuilder
    private var chromeControl: some View {
        if let s = session, s.tool == "claude" {
            Button { AppModel.shared.setChrome(s.id, on: !s.chrome) } label: {
                HeaderControl(active: s.chrome, tint: s.chrome ? senderBlue : nil) { Image(systemName: "globe") }
            }
            .buttonStyle(.plain)
            .help(s.chrome ? "Claude can use your Chrome browser. Click to turn off; Claude restarts on this conversation."
                           : "Let Claude use your Chrome browser (Claude in Chrome). Claude restarts on this conversation.")
            .accessibilityLabel("Claude in Chrome")
            .accessibilityValue(s.chrome ? "On" : "Off")
        }
    }

    /// How the agent decides whether to ask before a tool runs, changeable on the spot.
    private var modeMenu: some View {
        let mode = ChatFormat.mode(state.permissionMode)
        return Menu {
            ForEach(ChatFormat.modes, id: \.id) { m in
                Button { setMode(m.id) } label: {
                    Label {
                        Text("\(ChatFormat.mode(m.id)) — \(m.detail)")
                    } icon: {
                        if m.id == state.permissionMode { Image(systemName: "checkmark") }
                    }
                }
            }
        } label: {
            HeaderControl {
                HStack(spacing: 5) {
                    Image(systemName: "hand.raised.fill")
                    Text(mode).fontWeight(.medium)
                    Image(systemName: "chevron.up.chevron.down").font(AppFont.system(size: 8, weight: .semibold)).foregroundStyle(theme.muted)
                }
            }
        }
        .menuStyle(.borderlessButton)
        .menuIndicator(.hidden)
        .fixedSize()
        .help("Permission mode: \(mode). Click to change how it decides whether to ask.")
        .accessibilityLabel("Permission mode")
        .accessibilityValue(mode)
    }

    // MARK: Breakdown popovers

    @ViewBuilder
    private func breakdown(_ p: MetricPanel) -> some View {
        VStack(alignment: .leading, spacing: AppSpacing.md) {
            Text(p.title).font(AppFont.section)
            switch p {
            case .cost:
                row("Total", ChatFormat.cost(state.costUSD))
                if !modelLabel.isEmpty { row("Model", modelLabel) }
                Text("The agent reports one total for this conversation, so cost is not split by input, output or cache.")
                    .font(AppFont.meta).foregroundStyle(theme.muted).fixedSize(horizontal: false, vertical: true)
            case .tokens:
                let u = state.usage
                row("Input", ChatFormat.tokens(u.input))
                row("Output", ChatFormat.tokens(u.output))
                row("Cache read", ChatFormat.tokens(u.cacheRead))
                row("Cache write", ChatFormat.tokens(u.cacheCreate))
                Divider()
                row("Total", ChatFormat.tokens(u.total))
            case .context:
                row("Capacity", ChatFormat.tokens(state.contextWindow))
                row("Used", ChatFormat.tokens(state.context))
                row("Remaining", ChatFormat.tokens(max(0, state.contextWindow - state.context)))
                if let f = ChatFormat.contextFraction(used: state.context, window: state.contextWindow) {
                    row("Utilization", "\(Int((f * 100).rounded()))%")
                }
            }
        }
        .padding(AppSpacing.xl)
        .zoomedFrame(width: 260, alignment: .leading)
    }

    private func row(_ label: String, _ value: String) -> some View {
        HStack {
            Text(label).foregroundStyle(theme.muted)
            Spacer(minLength: 12)
            Text(value).fontWeight(.medium).monospacedDigit()
        }
        .font(AppFont.body)
    }
}

/// The metric breakdowns the session header can open.
private enum MetricPanel: Hashable {
    case cost, tokens, context

    var title: String {
        switch self {
        case .cost: "Errand cost"
        case .tokens: "Tokens"
        case .context: "Context window"
        }
    }
}

/// How full the context window is: a small ring that turns amber, then red, as it fills.
private struct ContextRing: View {
    @Environment(\.appTheme) private var theme
    let fraction: Double

    var body: some View {
        ZStack {
            Circle().stroke(theme.text.opacity(0.12), lineWidth: 2.5)
            Circle().trim(from: 0, to: max(0.03, min(fraction, 1)))
                .stroke(fraction > 0.85 ? theme.bad : (fraction > 0.6 ? theme.wait : theme.accent),
                        style: StrokeStyle(lineWidth: 2.5, lineCap: .round))
                .rotationEffect(.degrees(-90))
        }
        .frame(width: 13, height: 13)
    }
}

/// A control in the session header: one height, one radius, a subtle hover surface.
private struct HeaderControl<Content: View>: View {
    @Environment(\.appTheme) private var theme
    var active = false
    var tint: Color?
    @State private var hovering = false
    @ViewBuilder var content: Content

    var body: some View {
        content
            .font(AppFont.body)
            .foregroundStyle(tint ?? theme.text)
            .padding(.horizontal, AppSpacing.md)
            .frame(minWidth: 28, minHeight: 26)
            .background(
                theme.text.opacity(active ? 0.16 : (hovering ? 0.12 : 0.07)),
                in: RoundedRectangle(cornerRadius: AppRadius.control, style: .continuous)
            )
            .contentShape(RoundedRectangle(cornerRadius: AppRadius.control, style: .continuous))
            .onHover { hovering = $0 }
            .appAnimation(AppMotion.hover, value: hovering)
    }
}

// MARK: - Layout

/// Lays out identity, metrics and controls (in that order) in one row while the identity keeps at
/// least `identityMin` of width. Narrower, the metrics move to a second line under the row and the
/// identity takes the room beside the controls. One measuring pass and no duplicate view trees,
/// unlike `ViewThatFits`, which lays out every alternative on each layout pass.
struct SessionHeaderLayout: Layout {
    var gap: CGFloat
    var rowGap: CGFloat
    var identityMin: CGFloat

    private struct Plan {
        var identity: CGSize, metrics: CGSize, controls: CGSize
        var singleRow: Bool
        var size: CGSize
    }

    private func plan(_ subviews: Subviews, width: CGFloat?) -> Plan {
        let identity = subviews[0].sizeThatFits(.unspecified)
        let metrics = subviews[1].sizeThatFits(.unspecified)
        let controls = subviews[2].sizeThatFits(.unspecified)
        let needed = identityMin + gap + metrics.width + gap + controls.width
        let single = width.map { needed <= $0 } ?? true
        let rowHeight = max(identity.height, controls.height)
        let size: CGSize
        if single {
            size = CGSize(width: width ?? identity.width + gap + metrics.width + gap + controls.width,
                          height: max(rowHeight, metrics.height))
        } else {
            size = CGSize(width: width ?? identity.width, height: rowHeight + rowGap + metrics.height)
        }
        return Plan(identity: identity, metrics: metrics, controls: controls, singleRow: single, size: size)
    }

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        guard subviews.count == 3 else { return .zero }
        return plan(subviews, width: proposal.width).size
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        guard subviews.count == 3 else { return }
        let p = plan(subviews, width: bounds.width)
        /// Places a subview with its leading edge at `x`, vertically centred on `y`.
        func place(_ i: Int, x: CGFloat, y: CGFloat, width: CGFloat, height: CGFloat) {
            subviews[i].place(at: CGPoint(x: x, y: y), anchor: .leading, proposal: ProposedViewSize(width: width, height: height))
        }
        let controlsX = bounds.maxX - p.controls.width
        if p.singleRow {
            let mid = bounds.minY + p.size.height / 2
            let metricsX = controlsX - gap - p.metrics.width
            place(2, x: controlsX, y: mid, width: p.controls.width, height: p.controls.height)
            place(1, x: metricsX, y: mid, width: p.metrics.width, height: p.metrics.height)
            place(0, x: bounds.minX, y: mid, width: min(p.identity.width, metricsX - gap - bounds.minX), height: p.identity.height)
        } else {
            let rowHeight = max(p.identity.height, p.controls.height)
            let mid = bounds.minY + rowHeight / 2
            place(2, x: controlsX, y: mid, width: p.controls.width, height: p.controls.height)
            place(0, x: bounds.minX, y: mid, width: min(p.identity.width, controlsX - gap - bounds.minX), height: p.identity.height)
            place(1, x: bounds.minX, y: bounds.minY + rowHeight + rowGap + p.metrics.height / 2,
                  width: min(p.metrics.width, bounds.width), height: p.metrics.height)
        }
    }
}
