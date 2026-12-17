import XCTest
@testable import AgentKit

final class VideoFramesTests: XCTestCase {
    func testLongRecordingGetsEightEvenlySpacedFrames() {
        let t = VideoFrames.times(duration: 80)
        XCTAssertEqual(t.count, 8)
        XCTAssertEqual(t.first ?? 0, 5, accuracy: 0.0001)
        XCTAssertEqual(t.last ?? 0, 75, accuracy: 0.0001)
        for (a, b) in zip(t, t.dropFirst()) { XCTAssertEqual(b - a, 10, accuracy: 0.0001) }
    }

    func testShortRecordingGetsOneFramePerSecond() {
        XCTAssertEqual(VideoFrames.times(duration: 3).count, 3)
        XCTAssertEqual(VideoFrames.times(duration: 2.2).count, 3)
        let one = VideoFrames.times(duration: 0.4)
        XCTAssertEqual(one.count, 1)
        XCTAssertEqual(one[0], 0.2, accuracy: 0.0001)
    }

    func testFramesStayInsideTheRecording() {
        for d in [0.1, 1, 7.9, 8, 9, 600] {
            for time in VideoFrames.times(duration: d) { XCTAssertTrue(time > 0 && time < d, "\(time) of \(d)") }
        }
    }

    func testUnknownOrEmptyDurationGivesNoFrames() {
        XCTAssertTrue(VideoFrames.times(duration: 0).isEmpty)
        XCTAssertTrue(VideoFrames.times(duration: -3).isEmpty)
        XCTAssertTrue(VideoFrames.times(duration: .nan).isEmpty)
        XCTAssertTrue(VideoFrames.times(duration: .infinity).isEmpty)
        XCTAssertTrue(VideoFrames.times(duration: 10, maxFrames: 0).isEmpty)
    }

    func testRecognisesRecordingsAndNamesFrames() {
        XCTAssertTrue(VideoFrames.isVideo(name: "Screen Recording.MOV"))
        XCTAssertTrue(VideoFrames.isVideo(name: "a.mp4"))
        XCTAssertTrue(VideoFrames.isVideo(name: "a.m4v"))
        XCTAssertFalse(VideoFrames.isVideo(name: "a.png"))
        XCTAssertFalse(VideoFrames.isVideo(name: "mov"))
        XCTAssertEqual(VideoFrames.frameName(of: "bug.mov", index: 3), "bug frame 3.png")
    }
}
