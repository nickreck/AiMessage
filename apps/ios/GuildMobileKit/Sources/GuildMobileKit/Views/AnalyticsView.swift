import AgentKit
import SwiftUI

/// Analytics, as the Mac's window: one of your Macs, nine tabs under one period picker with arrows to page back, the
/// plain line saying what the tab answers, and how old the figures are. A row that names a commission opens it.
struct AnalyticsView: View {
    @State private var model: AnalyticsModel
    let open: (Destination) -> Void
    @Environment(\.dismiss) private var dismiss

    init(home: HomeModel, open: @escaping (Destination) -> Void) {
        _model = State(initialValue: AnalyticsModel(home: home))
        self.open = open
    }

    var body: some View {
        NavigationStack {
            Group {
                if model.machines.isEmpty {
                    ContentUnavailableView("No Mac yet", systemImage: "desktopcomputer",
                                           description: Text("Analytics comes from one of your Macs. Turn on Cloud sync in Guild on your Mac."))
                } else {
                    page
                }
            }
            .background(Color(.systemGroupedBackground))
            .navigationTitle("Analytics")
            .navigationSubtitle(model.rangeText)
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .confirmationAction) { Button("Done") { dismiss() } }
                if model.machines.count > 1 {
                    ToolbarItem(placement: .topBarLeading) { machinePicker }
                }
            }
        }
    }

    private var page: some View {
        ScrollView {
            LazyVStack(alignment: .leading, spacing: 16) {
                TabChips(tab: $model.tab)
                if model.tab.followsPeriod { periodControls }
                Text(model.tab.summary).font(.footnote).foregroundStyle(.secondary)
                if let age = model.ageText { Text(age).font(.caption).foregroundStyle(.secondary) }
                content
            }
            .padding(16)
        }
        .refreshable { await model.refresh() }
        .task(id: "\(model.machineID)-\(model.tab.rawValue)-\(model.period.rawValue)-\(model.page)") { await model.load() }
    }

    private var machinePicker: some View {
        Menu {
            Picker("Mac", selection: $model.machineID) {
                ForEach(model.machines) { Text($0.name.isEmpty ? $0.machineID : $0.name).tag($0.machineID) }
            }
        } label: {
            Label(model.machine?.name ?? "Mac", systemImage: "desktopcomputer")
        }
        .accessibilityLabel("Mac")
    }

    private var periodControls: some View {
        HStack(spacing: 8) {
            Picker("Period", selection: $model.period) {
                ForEach(AnalyticsPeriod.allCases) { Text($0.label).tag($0) }
            }
            .pickerStyle(.segmented)
            Button { model.page += 1 } label: { Image(systemName: "chevron.left") }.accessibilityLabel("Earlier")
            Button { model.page = max(0, model.page - 1) } label: { Image(systemName: "chevron.right") }
                .disabled(model.page == 0).accessibilityLabel("Later")
            if model.page > 0 { Button("Now") { model.page = 0 } }
        }
    }

    @ViewBuilder private var content: some View {
        switch model.tab {
        case .overview: AnalyticsOverviewTab(model: model)
        case .delivery: AnalyticsDeliveryTab(model: model, opener: opener)
        case .quality: AnalyticsQualityTab(model: model, opener: opener)
        case .costs: AnalyticsCostsTab(model: model)
        case .agents: AnalyticsAgentsTab(model: model)
        case .code: AnalyticsCodeTab(model: model)
        case .memory: AnalyticsMemoryTab(model: model)
        case .questions: AnalyticsQuestionsTab(model: model, opener: opener)
        case .explore: AnalyticsExploreTab(model: model)
        }
    }

    /// What opens the commission with work id, when it is in a repo followed; nil when the phone can't open it.
    private func opener(_ id: String) -> (() -> Void)? {
        model.destination(ofWork: id).map { destination in { open(destination) } }
    }
}

/// The nine tabs as a row of chips that scrolls sideways, in the Mac's order and words.
private struct TabChips: View {
    @Binding var tab: AnalyticsTab

    var body: some View {
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: 8) {
                ForEach(AnalyticsTab.allCases) { choice in
                    Button { tab = choice } label: {
                        Text(choice.title)
                            .font(.subheadline.weight(tab == choice ? .semibold : .regular))
                            .padding(.horizontal, 12).padding(.vertical, 6)
                            .background(Capsule().fill(tab == choice ? Color.accentColor.opacity(0.18) : Color.secondary.opacity(0.12)))
                    }
                    .buttonStyle(.plain)
                    .accessibilityAddTraits(tab == choice ? .isSelected : [])
                }
            }
        }
        .accessibilityLabel("Analytics tab")
    }
}
