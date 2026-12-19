import XCTest
@testable import AgentKit

final class ToolDetailTests: XCTestCase {
    func testKnownKeysComeFirstInReadingOrder() {
        let f = ToolDetail.fields(#"{"timeout":5000,"command":"ls -la","description":"List files"}"#)
        XCTAssertEqual(f?.map(\.label), ["Description", "Command", "Timeout"])
        XCTAssertEqual(f?[1].value, "ls -la")
        XCTAssertEqual(f?[1].mono, true)
        XCTAssertEqual(f?[2].value, "5000")
    }

    func testBooleansAndEmptyValues() {
        let f = ToolDetail.fields(#"{"run_in_background":true,"note":""}"#)
        XCTAssertEqual(f, [ToolField(label: "Run in background", value: "yes", mono: false)])
    }

    func testNestedValuesArePrettyPrinted() {
        let f = ToolDetail.fields(#"{"todos":[{"a":1}]}"#)
        XCTAssertEqual(f?.first?.mono, true)
        XCTAssertTrue(f?.first?.value.contains("\n") == true)
    }

    func testNotAnObjectGivesNil() {
        XCTAssertNil(ToolDetail.fields(#"{"command":"cut off"#))
        XCTAssertNil(ToolDetail.fields("plain"))
        XCTAssertNil(ToolDetail.fields("{}"))
    }

    func testResultIndentsJSONAndTrimsText() {
        XCTAssertEqual(ToolDetail.result("  hello\n"), "hello")
        XCTAssertEqual(ToolDetail.result(#"{"b":1,"a":2}"#), "{\n  \"a\" : 2,\n  \"b\" : 1\n}")
        XCTAssertEqual(ToolDetail.result("{not json"), "{not json")
    }

    func testHeadlinePrefersDescriptionOverCommand() {
        let h = ToolDetail.headline(input: #"{"command":"git status","description":"Show\n changes"}"#, summary: "git status")
        XCTAssertEqual(h.text, "Show changes")
        XCTAssertFalse(h.mono)
    }

    func testHeadlineFallsBackToSummary() {
        for input in [#"{"command":"ls","description":"  "}"#, #"{"file_path":"a.go"}"#, "{not json", ""] {
            let h = ToolDetail.headline(input: input, summary: "S")
            XCTAssertEqual(h.text, "S")
            XCTAssertTrue(h.mono)
        }
    }
}
