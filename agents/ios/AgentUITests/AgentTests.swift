import XCTest

/// Run the agent as a long-lived UI test.
///
/// The host launches the test with xcodebuild.
///   xcodebuild test-without-building -xctestrun <file> -destination id=<UDID>
/// Read REIN_AGENT_PORT from the test process environment.
/// Xcode removes the TEST_RUNNER_ prefix before launch.
final class AgentTests: XCTestCase {
    /// Keep the latest recorded XCTest failure for the HTTP handler.
    static var lastIssue: String?

    override func record(_ issue: XCTIssue) {
        // Record the failure without ending the test.
        AgentTests.lastIssue = issue.compactDescription
        NSLog("rein agent: XCTest issue: \(issue.compactDescription)")
    }

    func testRunAgent() throws {
        continueAfterFailure = true
        let env = ProcessInfo.processInfo.environment
        let port = UInt16(env["REIN_AGENT_PORT"] ?? "") ?? 7100
        let agent = Agent()
        let server = try HTTPServer(port: port) { req in agent.handle(req) }
        server.start()
        NSLog("rein agent listening on 127.0.0.1:\(port)")
        while true {
            RunLoop.main.run(until: Date(timeIntervalSinceNow: 1))
        }
    }
}
