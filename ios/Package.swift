// swift-tools-version: 6.0

import PackageDescription

let package = Package(
    name: "LanTube",
    platforms: [
        .iOS(.v17),
        .macOS(.v14),
    ],
    products: [
        .library(
            name: "LanTube",
            targets: ["LanTube"]
        ),
    ],
    targets: [
        .target(
            name: "LanTube"
        ),
    ]
)
