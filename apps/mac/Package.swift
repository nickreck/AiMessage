// swift-tools-version: 6.2
import PackageDescription

let package = Package(
    name: "AiMessage",
    platforms: [.macOS(.v26)],
    products: [
        .executable(name: "AiMessage", targets: ["AiMessage"])
    ],
    dependencies: [
        .package(url: "https://github.com/migueldeicaza/SwiftTerm", from: "1.5.0")
    ],
    targets: [
        .target(name: "AgentKit"),
        .testTarget(name: "AgentKitTests", dependencies: ["AgentKit"]),
        .executableTarget(
            name: "AiMessage",
            dependencies: [
                "AgentKit",
                .product(name: "SwiftTerm", package: "SwiftTerm"),
            ]
        ),
    ]
)
