/// The Guild cloud service that ships with Guild, for apps that have no daemon to ask, such as
/// the iPhone app. A Go test keeps both values equal to the daemon's defaults in internal/config.
public enum CloudDefaults {
    /// The address of the shipped cloud service: https and the host, nothing else.
    public static let address = "https://dfqo02a99dqm8.cloudfront.net"
    /// The client id of Guild's GitHub OAuth app, which signs people in to the cloud.
    public static let gitHubClientID = "Ov23liOfjQH7D9QrL8J9"
}
