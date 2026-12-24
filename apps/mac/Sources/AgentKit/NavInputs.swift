import Foundation

/// Everything the work list (the page's groups, the bar's pills and the filter counts) is built from. The app keeps the list it
/// built with the inputs it built it from, and builds again only when these differ, so a toast or a sheet does not rebuild it.
/// `Errand` is the app's session type, which lives outside AgentKit.
public struct NavInputs<Errand: Equatable>: Equatable {
    public var works: [WorkItem]
    /// The open sessions: the errands among them are listed, and the open item may be one of a commission's agents.
    public var sessions: [Errand]
    public var closedTasks: [Errand]
    public var teammates: [CloudTeammateItem]
    public var query: String
    public var stateFilter: NavStateFilter
    public var kindFilter: NavKindFilter
    public var projectFilter: String
    public var ownerFilter: NavOwnerFilter
    public var personFilter: String
    public var myLogin: String
    public var grouping: NavGrouping
    public var barSort: NavSort
    public var groupLimits: [String: Int]
    public var seenResults: Set<String>
    public var projectTitles: [String: String]
    /// The id of the open (or selected) item, which the bar keeps in view.
    public var current: String?

    public init(works: [WorkItem], sessions: [Errand], closedTasks: [Errand], teammates: [CloudTeammateItem], query: String,
                stateFilter: NavStateFilter, kindFilter: NavKindFilter, projectFilter: String, ownerFilter: NavOwnerFilter,
                personFilter: String, myLogin: String, grouping: NavGrouping, barSort: NavSort, groupLimits: [String: Int],
                seenResults: Set<String>, projectTitles: [String: String], current: String?) {
        self.works = works
        self.sessions = sessions
        self.closedTasks = closedTasks
        self.teammates = teammates
        self.query = query
        self.stateFilter = stateFilter
        self.kindFilter = kindFilter
        self.projectFilter = projectFilter
        self.ownerFilter = ownerFilter
        self.personFilter = personFilter
        self.myLogin = myLogin
        self.grouping = grouping
        self.barSort = barSort
        self.groupLimits = groupLimits
        self.seenResults = seenResults
        self.projectTitles = projectTitles
        self.current = current
    }
}
