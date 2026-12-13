import XCTest
@testable import AgentKit

final class PaletteTests: XCTestCase {
    func testContrast() {
        XCTAssertEqual(Palette.contrast("#000000", "#FFFFFF"), 21, accuracy: 0.001)
        XCTAssertEqual(Palette.contrast("#FFF", "#000"), 21, accuracy: 0.001)
        XCTAssertEqual(Palette.contrast("#ECEFF4", "#2E3440"), 10.84, accuracy: 0.01)
    }

    func testNormalizedHex() {
        XCTAssertEqual(Palette.normalizedHex("#abc"), "#AABBCC")
        XCTAssertEqual(Palette.normalizedHex("abc"), "#AABBCC")
        XCTAssertEqual(Palette.normalizedHex("aabbcc"), "#AABBCC")
        XCTAssertEqual(Palette.normalizedHex("#AABBCC"), "#AABBCC")
        XCTAssertEqual(Palette.normalizedHex("#aabbccdd"), "#AABBCC")
        XCTAssertNil(Palette.normalizedHex("#aabbcc00"))
        XCTAssertNil(Palette.normalizedHex("#12"))
        XCTAssertNil(Palette.normalizedHex("#ggg"))
        XCTAssertNil(Palette.normalizedHex(""))
    }

    func testLabelHex() {
        XCTAssertEqual(Palette.labelHex(onAccent: "#88C0D0", background: "#2E3440"), "#2E3440")
        XCTAssertEqual(Palette.labelHex(onAccent: "#A71930", background: "#121212"), "#FFFFFF")
        XCTAssertEqual(Palette.labelHex(onAccent: "#E87722", background: "#0C2340"), "#0C2340")
    }

    func testGradeAndTitles() {
        XCTAssertEqual(Palette.grade(7), "AAA")
        XCTAssertEqual(Palette.grade(4.5), "AA")
        XCTAssertEqual(Palette.grade(3), "Large text")
        XCTAssertEqual(Palette.grade(2.9), "Low")
        XCTAssertEqual(Palette.title(forScheme: "system"), "System")
        XCTAssertEqual(Palette.title(forScheme: "falcons"), "Atlanta Falcons")
        XCTAssertEqual(Palette.title(forScheme: "nordic"), "Nordic")
        XCTAssertEqual(Palette.title(forScheme: "my theme"), "My theme")
    }
}
