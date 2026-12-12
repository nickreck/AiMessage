import AgentKit
import SwiftUI

struct RootView: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.openWindow) private var openWindow
    @State private var keys = ListKeyMonitor()

    var body: some View {
        NavigationSplitView(columnVisibility: $model.columns) {
            Rail()
                .navigationSplitViewColumnWidth(min: 240, ideal: 280)
        } detail: {
            VStack(spacing: 0) {
                if let info = model.update { UpdateBanner(info: info) }
                BudgetBar()
                Divider()
                content
                HintBar()
            }
        }
        .toolbar { toolbar }
        .sheet(item: $model.sheet) { kind in
            sheet(for: kind).environmentObject(model)
        }
        .overlay(alignment: .bottom) { toastView }
        .background(WindowAccessor { window in keys.install(window: window, model: model) })
        .onAppear { model.openWindow = { openWindow(id: "main") } }
    }

    @ViewBuilder
    private var content: some View {
        if let target = model.open {
            if model.splitPartner != nil {
                // Compare: both agents' terminals side by side.
                HSplitView {
                    ForEach(model.comparePair, id: \.self) { sid in
                        TerminalScreen(target: .session(sid))
                            .id(OpenTarget.session(sid).key)
                            .frame(minWidth: 320)
                    }
                }
            } else {
                TerminalScreen(target: target)
                    .id(target.key)
            }
        } else if let session = model.selected {
            DetailView(session: session)
        } else {
            ContentUnavailableView {
                Label(model.status == "Ready" ? "No session selected" : model.status, systemImage: "terminal")
            } description: {
                Text("Start one with New Session (\(model.keys("new"))).")
            } actions: {
                Button("New Session") { model.present(.newSession(background: false, compare: false)) }
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity)
        }
    }

    @ToolbarContentBuilder
    private var toolbar: some ToolbarContent {
        ToolbarItemGroup(placement: .navigation) {
            if model.open != nil {
                Button { model.back() } label: { Label("Back", systemImage: "chevron.left") }
                    .help("Back to the list (\(model.keys("back")))")
            }
        }
        ToolbarItemGroup(placement: .primaryAction) {
            BudgetSummary()
            Button { model.present(.newSession(background: false, compare: false)) } label: {
                Label("New", systemImage: "plus")
            }
            .help("New session (\(model.keys("new")))")
            Button { model.present(.newSession(background: false, compare: true)) } label: {
                Label("Compare", systemImage: "square.split.2x1")
            }
            .help("Start Claude and Grok on the same prompt")
            Button { model.present(.palette) } label: { Label("Palette", systemImage: "command") }
                .help("Command palette (\(model.keys("palette")))")
        }
    }

    @ViewBuilder
    private var toastView: some View {
        if let toast = model.toast {
            Text(toast)
                .padding(10)
                .background(.regularMaterial, in: RoundedRectangle(cornerRadius: 8))
                .padding(.bottom, 40)
                .onTapGesture { model.toast = nil }
                .task(id: toast) {
                    try? await Task.sleep(for: .seconds(5))
                    if model.toast == toast { model.toast = nil }
                }
        }
    }

    @ViewBuilder
    private func sheet(for kind: SheetKind) -> some View {
        switch kind {
        case .newSession(let background, let compare): NewSessionSheet(background: background, compare: compare)
        case .ship(let id): ShipSheet(sessionID: id)
        case .changeModel(let id): ChangeModelSheet(sessionID: id)
        case .rename(let id): RenameSheet(sessionID: id)
        case .diff(let id): DiffSheet(sessionID: id)
        case .analytics: AnalyticsSheet()
        case .memory: MemorySheet()
        case .todos: TodoSheet()
        case .palette: PaletteSheet()
        case .history: HistorySheet()
        case .doctor: DoctorSheet()
        case .help: HelpSheet()
        case .issue: IssueSheet()
        case .update: UpdateSheet()
        case .onboarding: OnboardingSheet()
        }
    }
}

struct BudgetSummary: View {
    @EnvironmentObject var model: AppModel
    var body: some View {
        let total = model.budget.obj("total")
        let spend = total.str("spend")
        let tokens = total.int("total_tokens") ?? 0
        Button { model.present(.analytics) } label: {
            Text(spend.isEmpty || spend == "unavailable" ? "\(Fmt.tokens(tokens)) tok" : "\(spend) · \(Fmt.tokens(tokens)) tok")
                .font(.caption.monospacedDigit())
                .foregroundStyle(BudgetBar.color(total.str("level")))
        }
        .help("Spend and tokens this month")
    }
}

struct BudgetBar: View {
    @EnvironmentObject var model: AppModel

    static func color(_ level: String) -> Color {
        switch level {
        case "over": return .red
        case "warn": return .orange
        default: return .secondary
        }
    }

    var body: some View {
        let tools = model.budget.list("tools")
        HStack(spacing: 16) {
            if tools.isEmpty {
                Text("No usage recorded this month").foregroundStyle(.secondary)
            }
            ForEach(tools.indices, id: \.self) { i in
                item(tools[i])
            }
            Spacer()
        }
        .font(.caption.monospacedDigit())
        .padding(.horizontal, 12)
        .padding(.vertical, 6)
        .contentShape(Rectangle())
        .onTapGesture { model.present(.analytics) }
    }

    private func item(_ tool: JSON) -> some View {
        let level = tool.str("level")
        let spend = tool.str("spend")
        var parts = [tool.str("tool")]
        if spend == "unavailable" || spend.isEmpty {
            parts.append("spend unavailable")
        } else if let cap = tool.double("spend_budget") {
            parts.append("\(spend) of \(Fmt.dollars(cap))")
        } else {
            parts.append(spend)
        }
        let tokens = Fmt.tokens(tool.int("total_tokens") ?? 0)
        if let cap = tool.int("token_budget") {
            parts.append("\(tokens) of \(Fmt.tokens(cap)) tokens")
        } else {
            parts.append("\(tokens) tokens")
        }
        return HStack(spacing: 4) {
            if level == "over" || level == "warn" {
                Image(systemName: "exclamationmark.triangle.fill")
            }
            Text(parts.joined(separator: " · "))
        }
        .foregroundStyle(Self.color(level))
    }
}

struct HintBar: View {
    @EnvironmentObject var model: AppModel
    var body: some View {
        HStack(spacing: 14) {
            if model.open != nil {
                hint("back", "back")
                hint("palette", "palette")
            } else {
                Text("j/k move").foregroundStyle(.secondary)
                hint("open", "open")
                hint("new", "new")
                hint("ship", "ship")
                hint("analytics", "analytics")
                hint("search", "search")
                hint("palette", "palette")
                hint("help", "help")
            }
            Spacer()
            Text(model.status == "Ready" ? "" : model.status).foregroundStyle(.secondary)
        }
        .font(.caption)
        .padding(.horizontal, 12)
        .padding(.vertical, 6)
        .background(.bar)
    }

    @ViewBuilder
    private func hint(_ action: String, _ title: String) -> some View {
        if let first = model.keymap[action]?.first {
            HStack(spacing: 3) {
                Text(Keymap.label(first)).bold()
                Text(title)
            }
            .foregroundStyle(.secondary)
        }
    }
}

struct UpdateBanner: View {
    @EnvironmentObject var model: AppModel
    let info: JSON
    var body: some View {
        HStack {
            Image(systemName: "arrow.down.circle")
            Text("An update is available (\(info.str("latest").isEmpty ? "new version" : info.str("latest"))).")
            Text(info.str("command")).font(.caption.monospaced()).textSelection(.enabled)
            Spacer()
            Button("Update") { model.openHelper(kind: "update", title: "Update") }
            Button("Dismiss") { model.dismissUpdateBanner() }
        }
        .padding(8)
        .background(Color.accentColor.opacity(0.12))
    }
}
