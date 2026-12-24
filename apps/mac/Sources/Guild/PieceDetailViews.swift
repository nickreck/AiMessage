import AgentKit
import SwiftUI

// What sits under a piece on the pieces board: how it was graded and how its review went. Plain words
// throughout (RubricText and ReviewText hold them); old graphs show only what they carry.

// MARK: - How it was graded

/// The eight category scores in a compact grid, the facts that were true and who said so, the risk and the
/// reason this builder was chosen. Closed until asked for.
struct PieceGradeDetail: View {
    let piece: PieceRow
    @State private var open = SnapshotFixture.openAll

    var body: some View {
        let b = piece.breakdown
        if b.hasCategories {
            DisclosureGroup(isExpanded: $open) {
                VStack(alignment: .leading, spacing: AppSpacing.lg) {
                    scores(b)
                    if !b.facts.isEmpty { facts(b) }
                    if !b.floorText.isEmpty { Text(b.floorText).font(AppFont.meta).foregroundStyle(.secondary) }
                    if !piece.routeReason.isEmpty {
                        VStack(alignment: .leading, spacing: AppSpacing.xs) {
                            Text("Why this builder").font(AppFont.label)
                            Text(ActivityText.plain(piece.routeReason)).font(AppFont.meta).foregroundStyle(.secondary)
                                .fixedSize(horizontal: false, vertical: true).textSelection(.enabled)
                        }
                    }
                }
                .padding(.top, AppSpacing.sm)
            } label: {
                Text("How it was graded").font(AppFont.meta)
            }
            .font(AppFont.meta)
        } else if !piece.routeReason.isEmpty {
            // A graph from before the fact rubric has a grade and a route, and no breakdown.
            DisclosureGroup(isExpanded: $open) {
                Text(ActivityText.plain(piece.routeReason)).font(AppFont.meta).foregroundStyle(.secondary)
                    .fixedSize(horizontal: false, vertical: true).padding(.top, AppSpacing.sm)
            } label: {
                Text("Why this builder").font(AppFont.meta)
            }
        }
    }

    private func scores(_ b: GradeBreakdown) -> some View {
        let half = (b.categories.count + 1) / 2
        func column(_ items: ArraySlice<CategoryScore>) -> some View {
            VStack(alignment: .leading, spacing: AppSpacing.xs) {
                ForEach(items) { c in
                    HStack(spacing: AppSpacing.sm) {
                        Text(c.name).foregroundStyle(c.score > 1 ? Color.primary : Color.secondary).lineLimit(1)
                        Spacer(minLength: AppSpacing.sm)
                        ScoreDots(score: c.score)
                    }
                    .accessibilityElement(children: .combine)
                    .accessibilityLabel("\(c.name), \(c.score) of 5")
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        return HStack(alignment: .top, spacing: AppSpacing.wide) {
            column(b.categories.prefix(half))
            Divider()
            column(b.categories.dropFirst(half))
        }
        .fixedSize(horizontal: false, vertical: true)
        .font(AppFont.meta)
    }

    private func facts(_ b: GradeBreakdown) -> some View {
        VStack(alignment: .leading, spacing: AppSpacing.sm) {
            Text("What raised it").font(AppFont.label)
            ForEach(b.facts) { f in
                VStack(alignment: .leading, spacing: AppSpacing.hairline) {
                    Text(RubricText.category(f.category) + ": " + f.text.lowercased()).font(AppFont.meta)
                    let because = f.because
                    Text(RubricText.setBy(f.setBy) + (because.isEmpty ? "" : ": " + because))
                        .font(AppFont.meta).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true).textSelection(.enabled)
                }
            }
            if !b.riskText.isEmpty { Text(b.riskText).font(AppFont.meta).foregroundStyle(.secondary) }
        }
    }
}

/// A score of 1 to 5 as five small dots.
private struct ScoreDots: View {
    @Environment(\.appTheme) private var theme
    let score: Int

    var body: some View {
        HStack(spacing: 2) {
            ForEach(1...5, id: \.self) { i in
                Circle().fill(i <= score ? (score >= 4 ? theme.wait : theme.accent) : theme.text.opacity(0.15)).frame(width: 5, height: 5)
            }
        }
        .accessibilityHidden(true)
    }
}

// MARK: - Review of a piece

/// Where a piece stands in review: the round, the newest verdict, the reviewer's model and who chose it,
/// findings by severity, and the planner's reason when it accepted over a verdict that asked for changes.
/// Earlier rounds are folded away.
struct PieceReviewBlock: View {
    @EnvironmentObject var model: AppModel
    @ObservedObject var controller: WorkController
    let piece: PieceRow
    @State private var showEarlier = SnapshotFixture.openAll
    @State private var earlier: [PieceReview] = []

    /// How many send-backs a piece gets before it fails for the owner to decide (a commission may set its own).
    private let limit = 3
    private var inReview: Bool { piece.status == "reviewing" }
    /// The newest review is the one of the current round; while a later round is out it is the previous one.
    private var current: PieceReview? { piece.review }
    private var waiver: ReviewWaiver? { ReviewWaiver.of(piece: piece.id, in: controller.feed.entries) }

    var body: some View {
        if piece.hasReview {
            VStack(alignment: .leading, spacing: AppSpacing.md) {
                HStack(spacing: AppSpacing.sm) {
                    Text(ReviewText.round(max(piece.reviewRound, current?.round ?? 0), of: limit)).font(AppFont.label)
                    if !inReview, let current {
                        TonePill(text: current.verdictText, tone: ReviewText.tone(current.verdict))
                    }
                    Spacer(minLength: 0)
                }
                if let reviewer = piece.reviewer {
                    Text(reviewer.text).font(AppFont.meta).foregroundStyle(.secondary)
                        .fixedSize(horizontal: false, vertical: true).textSelection(.enabled)
                }
                if let current {
                    if inReview {
                        Text("Last round: " + current.verdictText.lowercased() + ".").font(AppFont.meta).foregroundStyle(.secondary)
                    }
                    ReviewFindings(review: current)
                }
                if let waiver {
                    Label {
                        Text("Accepted anyway: " + waiver.reason)
                            .fixedSize(horizontal: false, vertical: true).textSelection(.enabled)
                    } icon: { Image(systemName: "exclamationmark.bubble") }
                    .font(AppFont.meta).foregroundStyle(.secondary)
                }
                if let cover = ReviewCoverNote.of(piece: piece.id, in: controller.feed.entries), !(current?.unchecked.isEmpty ?? true) {
                    Label { Text("How the master covered it: " + cover).fixedSize(horizontal: false, vertical: true).textSelection(.enabled) }
                        icon: { Image(systemName: "text.badge.checkmark") }
                        .font(AppFont.meta).foregroundStyle(.secondary)
                }
                if piece.reviewRound > 1 || earlier.count > 1 {
                    DisclosureGroup("All rounds", isExpanded: $showEarlier) {
                        ReviewHistory(reviews: earlier).frame(maxWidth: .infinity, alignment: .leading).padding(.top, AppSpacing.sm)
                    }
                    .font(AppFont.meta)
                    .task(id: "\(showEarlier)-\(piece.reviewRound)-\(piece.review?.id ?? 0)") {
                        guard showEarlier else { return }
                        if SnapshotFixture.useFixtures { earlier = piece.review.map { [$0] } ?? []; return }
                        if let obj = try? await model.getJSON("/v1/work/\(controller.workID)/pieces/\(piece.id)/reviews") {
                            earlier = PieceReview.list(obj)
                        }
                    }
                }
            }
        }
    }
}

/// The findings of a review, worst first: where, what, and the fix.
struct ReviewFindings: View {
    let review: PieceReview

    var body: some View {
        VStack(alignment: .leading, spacing: AppSpacing.md) {
            if !review.summary.isEmpty {
                Text(review.summary).font(AppFont.meta).foregroundStyle(.secondary)
                    .fixedSize(horizontal: false, vertical: true).textSelection(.enabled)
            }
            ForEach(review.severitiesPresent, id: \.self) { severity in
                VStack(alignment: .leading, spacing: AppSpacing.sm) {
                    Text(ReviewText.severity(severity)).font(AppFont.label)
                    ForEach(review.findings(severity)) { f in
                        VStack(alignment: .leading, spacing: AppSpacing.hairline) {
                            if !f.place.isEmpty { Text(f.place).font(AppFont.codeMeta).foregroundStyle(.secondary).textSelection(.enabled) }
                            Text(f.what).font(AppFont.meta).fixedSize(horizontal: false, vertical: true).textSelection(.enabled)
                            if !f.fix.isEmpty {
                                Text("Fix: " + f.fix).font(AppFont.meta).foregroundStyle(.secondary)
                                    .fixedSize(horizontal: false, vertical: true).textSelection(.enabled)
                            }
                        }
                    }
                }
            }
            if !review.unchecked.isEmpty {
                VStack(alignment: .leading, spacing: AppSpacing.sm) {
                    Text("Could not check").font(AppFont.label)
                    ForEach(Array(review.unchecked.enumerated()), id: \.offset) { _, u in
                        VStack(alignment: .leading, spacing: AppSpacing.hairline) {
                            Text(u.what).font(AppFont.meta)
                            if !u.evidence.isEmpty {
                                Text(u.evidence).font(AppFont.meta).foregroundStyle(.secondary)
                                    .fixedSize(horizontal: false, vertical: true).textSelection(.enabled)
                            }
                        }
                    }
                }
            }
            if review.findings.isEmpty && !review.checksText.isEmpty {
                Text(review.checksText).font(AppFont.meta).foregroundStyle(.secondary)
            }
        }
    }
}

/// Every round of a piece's review, oldest first.
private struct ReviewHistory: View {
    let reviews: [PieceReview]

    var body: some View {
        VStack(alignment: .leading, spacing: AppSpacing.lg) {
            if reviews.isEmpty {
                ProgressView().controlSize(.small)
            }
            ForEach(reviews) { r in
                VStack(alignment: .leading, spacing: AppSpacing.sm) {
                    HStack(spacing: AppSpacing.sm) {
                        Text("Round \(r.round)").font(AppFont.label)
                        TonePill(text: r.verdictText, tone: ReviewText.tone(r.verdict))
                        if !r.checksText.isEmpty { Text(r.checksText).font(AppFont.meta).foregroundStyle(.secondary) }
                    }
                    ReviewFindings(review: r)
                }
            }
        }
    }
}

// MARK: - Review of the whole change

/// The review of the integrated change, shown on the request page once it exists.
struct WholeChangeReviewCard: View {
    @ObservedObject var controller: WorkController
    @State private var open = SnapshotFixture.openAll

    var body: some View {
        if let review = PieceReview.wholeChange(controller.feed.entries) {
            VStack(alignment: .leading, spacing: AppSpacing.xl) {
                HStack(alignment: .firstTextBaseline) {
                    Text("Review of the whole change").font(AppFont.section)
                    Spacer()
                    TonePill(text: review.verdictText, tone: ReviewText.tone(review.verdict))
                }
                OverviewCard {
                    VStack(alignment: .leading, spacing: AppSpacing.md) {
                        ReviewFindings(review: review)
                        if review.findings.isEmpty && review.summary.isEmpty && review.checksText.isEmpty {
                            Text("The reviewer found nothing to change.").font(AppFont.meta).foregroundStyle(.secondary)
                        }
                        if let cover = ReviewCoverNote.wholeChange(in: controller.feed.entries), !review.unchecked.isEmpty {
                            Label { Text("How the master covered it: " + cover).fixedSize(horizontal: false, vertical: true).textSelection(.enabled) }
                                icon: { Image(systemName: "text.badge.checkmark") }
                                .font(AppFont.meta).foregroundStyle(.secondary)
                        }
                        if let why = ReviewWaiver.wholeChange(in: controller.feed.entries), !review.approved {
                            Label { Text("The master finished anyway: " + why).fixedSize(horizontal: false, vertical: true).textSelection(.enabled) }
                                icon: { Image(systemName: "exclamationmark.bubble") }
                                .font(AppFont.meta).foregroundStyle(.secondary)
                        }
                    }
                    .padding(AppSpacing.xl)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
        }
    }
}

// MARK: - Questions

/// Every question a builder or reviewer put to the planner on this request, closed until asked for.
struct QuestionsSection: View {
    @ObservedObject var controller: WorkController
    @AppStorage("request.questionsExpanded") private var storedOpen = false
    @State private var forced = SnapshotFixture.openAll
    private var open: Binding<Bool> { Binding(get: { storedOpen || forced }, set: { storedOpen = $0; forced = false }) }

    var body: some View {
        let list = controller.questions
        DisclosureGroup(isExpanded: open) {
            OverviewCard {
                if list.items.isEmpty {
                    Text("No question has been asked yet.").font(AppFont.body).foregroundStyle(.secondary).padding(AppSpacing.xl)
                } else {
                    QuestionRows(items: list.items, showRequest: false)
                }
            }
            .padding(.top, AppSpacing.sm)
        } label: {
            HStack(spacing: AppSpacing.sm) {
                Text("Questions").font(AppFont.section)
                if !list.items.isEmpty { Text("\(list.items.count)").font(AppFont.meta).foregroundStyle(.secondary).monospacedDigit() }
                if list.summary.waiting > 0 { TonePill(text: "\(list.summary.waiting) waiting", tone: .wait) }
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .onChange(of: open.wrappedValue) { _, now in controller.questionsOpen = now }
        .onAppear { controller.questionsOpen = open.wrappedValue }
        .onDisappear { controller.questionsOpen = false }
    }
}

/// Questions as rows: who asked, the question, what the planner did, and the answer on expand.
struct QuestionRows: View {
    @EnvironmentObject var model: AppModel
    let items: [QuestionItem]
    /// The all-requests list names the request and links to it.
    let showRequest: Bool

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            ForEach(Array(items.enumerated()), id: \.element.id) { i, q in
                if i > 0 { Divider().padding(.leading, AppSpacing.xl) }
                QuestionRowView(question: q, showRequest: showRequest)
            }
        }
    }
}

private struct QuestionRowView: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.dismiss) private var dismiss
    let question: QuestionItem
    let showRequest: Bool
    @State private var open = SnapshotFixture.openAll

    var body: some View {
        // A hand-made disclosure: the stock one centres its chevron on the whole label, which sits below the
        // first line of a question that wraps.
        VStack(alignment: .leading, spacing: 0) {
            HStack(alignment: .firstTextBaseline, spacing: AppSpacing.md) {
                Image(systemName: "chevron.right").font(AppFont.system(size: 9, weight: .semibold)).foregroundStyle(.secondary)
                    .rotationEffect(.degrees(open ? 90 : 0)).frame(width: 10)
                VStack(alignment: .leading, spacing: AppSpacing.xs) {
                    HStack(alignment: .firstTextBaseline, spacing: AppSpacing.sm) {
                        Text(question.question).font(AppFont.body).lineLimit(open ? nil : 2).multilineTextAlignment(.leading)
                        Spacer(minLength: AppSpacing.md)
                        TonePill(text: question.outcome, tone: question.tone)
                    }
                    HStack(spacing: AppSpacing.sm) {
                        Text(question.askerLine)
                        if showRequest && !question.workTitle.isEmpty { Text("· " + question.workTitle).lineLimit(1) }
                    }
                    .font(AppFont.meta).foregroundStyle(.secondary)
                }
            }
            .contentShape(Rectangle())
            .onTapGesture { withAnimation(.easeOut(duration: 0.15)) { open.toggle() } }
            .accessibilityElement(children: .combine)
            .accessibilityAddTraits(.isButton)
            .accessibilityValue(open ? "Expanded" : "Collapsed")
            if open {
                VStack(alignment: .leading, spacing: AppSpacing.md) {
                    if !question.context.isEmpty { labelled("What it was doing", question.context) }
                    if !question.answer.isEmpty { labelled("The master's answer", question.answer) }
                    if !question.ownerAnswer.isEmpty { labelled("Your answer", question.ownerAnswer) }
                    if !question.hasAnswer { Text("No answer yet.").font(AppFont.meta).foregroundStyle(.secondary) }
                    if showRequest && !question.workID.isEmpty {
                        Button("Open the commission") {
                            dismiss()
                            model.openWork(question.workID)
                        }
                        .buttonStyle(.link).font(AppFont.meta)
                    }
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(.leading, AppSpacing.xxl + AppSpacing.xs)
                .padding(.top, AppSpacing.sm)
            }
        }
        .padding(.horizontal, AppSpacing.xl).padding(.vertical, AppSpacing.lg)
    }

    private func labelled(_ title: String, _ text: String) -> some View {
        VStack(alignment: .leading, spacing: AppSpacing.hairline) {
            Text(title).font(AppFont.label)
            Text(text).font(AppFont.meta).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true).textSelection(.enabled)
        }
    }
}
