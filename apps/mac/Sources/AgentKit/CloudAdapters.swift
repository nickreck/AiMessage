import Foundation

// The Mac's own logic, fed from what the cloud syncs: a synced commission's stepper and needs, and its ledger entries as
// the Mac's WorkEntry, so the activity reads in the Mac's sentences. The list rows come from CloudTeammates.

extension CloudWork {
    /// The version of the plan waiting for approval, which work.approve and work.reject name; nil when none waits. A Mac
    /// that does not send plan_waiting yet is read from its phase.
    public var planToApprove: Int? {
        if planWaitingVersion > 0 { return planWaitingVersion }
        guard phase == WorkPhase.awaitingApproval.rawValue, let plan else { return nil }
        return plan.version
    }

    /// How many things wait on its owner: each open question entry, a plan and a budget to approve.
    var waiting: Int { questionEntries + (planToApprove == nil ? 0 : 1) + (budgetWaiting == nil ? 0 : 1) }

    /// The open questions, counted once per ledger entry however many things each asks.
    var questionEntries: Int { Set(questions.map(\.entry)).count }

    /// Its owner closed it.
    var isClosed: Bool { status == "closed" }

    var isPaused: Bool { paused || status == "paused" }
}

extension WorkStepper {
    /// The stepper of a synced commission.
    public init(cloud work: CloudWork) {
        self.init(phase: work.phase, paused: work.isPaused, closed: work.isClosed)
    }
}

extension WorkEntry {
    /// A synced ledger entry, with the part of its data the cloud carries, for ActivityText and WorkFeedView.
    public init?(cloud e: CloudWorkEntry) {
        var json: JSON = ["id": e.id, "kind": e.kind, "from_role": e.fromRole, "to_role": e.toRole, "title": e.title,
                          "class": e.entryClass, "body": e.body, "data": e.data.mapValues(\.any)]
        if let at = e.at { json["at"] = Self.atStyle.format(at) }
        self.init(json)
    }

    /// How a synced entry's time is written for WorkEntry, which reads it back with SessionOrder.date.
    private static let atStyle = Date.ISO8601FormatStyle(includingFractionalSeconds: true)
}
