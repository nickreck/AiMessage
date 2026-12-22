import AgentKit
import SwiftUI

/// The Work map: the commissions and errands of one project as cards, with arrows from what builds on to what it builds
/// on and dashed lines between related items. Clicking a card opens that item.
struct WorkMapSheet: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.dismiss) private var dismiss
    @State private var repo: String
    @State private var state = LinkMapState()
    @State private var loading = true

    private static let card = CGSize(width: 200, height: 64)
    private static let gap = CGSize(width: 90, height: 24)

    init(repo: String) { _repo = State(initialValue: repo) }

    private var layout: LinkMap.Layout { state.layout }
    private var projects: [String] { LinkMap.projects(known: model.projectNames, opened: repo) }

    var body: some View {
        VStack(alignment: .leading, spacing: AppSpacing.lg) {
            SheetHeader(title: "Work map", subtitle: "How the work in a project builds on itself")
            Picker("Project", selection: $repo) {
                ForEach(projects, id: \.self) { Text($0).tag($0) }
            }
            .fixedSize()
            ErrorLine(text: state.error)
            if loading {
                ProgressView()
            } else if layout.isEmpty && state.error.isEmpty {
                Text("Nothing in this project is linked yet.").foregroundStyle(.secondary)
            }
            ScrollView([.horizontal, .vertical]) { map }
            Text("Solid arrows: builds on. Dashed lines: related to. Faint lines are suggestions.")
                .font(AppFont.meta).foregroundStyle(.secondary)
        }
        .padding(AppSpacing.section)
        .frame(minWidth: 760, minHeight: 520)
        .task(id: "\(repo)-\(model.linksRevision)") { await load() }
    }

    private var map: some View {
        let width = CGFloat(layout.columns) * (Self.card.width + Self.gap.width)
        let height = CGFloat((layout.nodes.map { $0.row }.max() ?? -1) + 1) * (Self.card.height + Self.gap.height)
        return ZStack(alignment: .topLeading) {
            Canvas { context, _ in
                let centers = Dictionary(uniqueKeysWithValues: layout.nodes.map { ($0.id, center($0)) })
                for edge in layout.edges { draw(edge, centers: centers, in: &context) }
            }
            ForEach(layout.nodes) { node in
                cardView(node).position(center(node))
            }
        }
        .frame(width: width, height: height)
        .padding(AppSpacing.xl)
    }

    private func cardView(_ node: LinkMap.Node) -> some View {
        Button { open(node.item) } label: {
            VStack(alignment: .leading, spacing: AppSpacing.hairline) {
                Text(node.item.title.isEmpty ? node.item.kindText : node.item.title).font(AppFont.label).lineLimit(2)
                Text([node.item.kindText, node.item.status].filter { !$0.isEmpty }.joined(separator: " · "))
                    .font(AppFont.meta).foregroundStyle(.secondary).lineLimit(1)
            }
            .padding(AppSpacing.md)
            .frame(width: Self.card.width, height: Self.card.height, alignment: .leading)
            .background(RoundedRectangle(cornerRadius: 8).fill(Color(nsColor: .controlBackgroundColor)))
            .overlay(RoundedRectangle(cornerRadius: 8).stroke(Color.secondary.opacity(0.4)))
        }
        .buttonStyle(.plain)
        .help("Open \(node.item.title)")
    }

    private func center(_ node: LinkMap.Node) -> CGPoint {
        CGPoint(x: CGFloat(node.column) * (Self.card.width + Self.gap.width) + Self.card.width / 2,
                y: CGFloat(node.row) * (Self.card.height + Self.gap.height) + Self.card.height / 2)
    }

    private func draw(_ edge: LinkMap.Edge, centers: [String: CGPoint], in context: inout GraphicsContext) {
        guard let ca = centers[edge.from], let cb = centers[edge.to] else { return }
        let half = Self.card.width / 2
        let start = CGPoint(x: ca.x + (cb.x < ca.x ? -half : half), y: ca.y)
        let end = CGPoint(x: cb.x + (cb.x < ca.x ? half : -half), y: cb.y)
        var path = Path()
        path.move(to: start)
        let bend = (end.x - start.x) / 2
        path.addCurve(to: end, control1: CGPoint(x: start.x + bend, y: start.y), control2: CGPoint(x: end.x - bend, y: end.y))
        let colour = Color.secondary.opacity(edge.suggested ? 0.4 : 0.9)
        context.stroke(path, with: .color(colour), style: StrokeStyle(lineWidth: 1.5, dash: edge.buildsOn ? [] : [5, 4]))
        if edge.buildsOn { context.fill(arrowHead(at: end, from: CGPoint(x: end.x - bend, y: end.y)), with: .color(colour)) }
    }

    private func arrowHead(at tip: CGPoint, from tail: CGPoint) -> Path {
        let angle = atan2(tip.y - tail.y, tip.x - tail.x)
        var head = Path()
        head.move(to: tip)
        for side in [CGFloat.pi * 0.85, -CGFloat.pi * 0.85] {
            head.addLine(to: CGPoint(x: tip.x + 9 * cos(angle + side), y: tip.y + 9 * sin(angle + side)))
            head.move(to: tip)
        }
        return head.strokedPath(StrokeStyle(lineWidth: 1.5, lineCap: .round))
    }

    private func open(_ item: LinkItem) {
        dismiss()
        if item.isCommission { model.openWork(item.id) } else { model.openSession(item.id) }
    }

    private func load() async {
        state.loading(repo)
        loading = true
        defer { loading = false }
        do {
            state.loaded(LinkGraph(try await model.getJSON(LinkRequests.graph(repo: repo))))
        } catch {
            state.loadFailed(RelatedWorkSection.text(error))
        }
    }
}
