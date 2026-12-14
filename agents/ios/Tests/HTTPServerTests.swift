import Foundation

// Run the HTTP parser tests directly on macOS.
// Use make test-ios-agent without a simulator.

@main
struct HTTPServerTests {
    static var passed = 0
    static var failed = 0

    static func check(_ name: String, _ cond: @autoclosure () -> Bool, _ detail: String = "") {
        if cond() {
            passed += 1
        } else {
            failed += 1
            fputs("FAIL: \(name) \(detail)\n", stderr)
        }
    }

    static func expectBadRequest(_ name: String, _ raw: String) {
        do {
            _ = try HTTPServer.parse(Data(raw.utf8))
            failed += 1
            fputs("FAIL: \(name) expected bad_request error, got no error\n", stderr)
        } catch let e as APIError {
            check(name, e.status == 400 && e.code == "bad_request", "got \(e.status) \(e.code)")
        } catch {
            failed += 1
            fputs("FAIL: \(name) unexpected error: \(error)\n", stderr)
        }
    }

    static func main() {
        // Decode GET parameters.
        do {
            let raw = "GET /tree?visible=1&app=com.example%20app HTTP/1.1\r\nHost: agent\r\n\r\n"
            let req = try HTTPServer.parse(Data(raw.utf8))
            check("get method/path", req?.method == "GET" && req?.path == "/tree")
            check("get query", req?.query["visible"] == "1" && req?.query["app"] == "com.example app")
        } catch {
            failed += 1
            fputs("FAIL: get parse threw \(error)\n", stderr)
        }

        // Read JSON using Content-Length.
        do {
            let body = #"{"x":10,"y":20}"#
            let raw = "POST /input/tap HTTP/1.1\r\nContent-Length: \(body.utf8.count)\r\n\r\n\(body)"
            let req = try HTTPServer.parse(Data(raw.utf8))
            let json = try req?.json()
            check("post method/path", req?.method == "POST" && req?.path == "/input/tap")
            check("post json body", (json?["x"] as? Int) == 10 && (json?["y"] as? Int) == 20)
        } catch {
            failed += 1
            fputs("FAIL: post parse threw \(error)\n", stderr)
        }

        // Wait for incomplete headers and bodies.
        do {
            let partialHead = "GET /status HTTP/1.1\r\nHost: agent\r\n"
            let r1 = try HTTPServer.parse(Data(partialHead.utf8))
            check("incomplete header returns nil", r1 == nil)

            let partialBody = "POST /input/tap HTTP/1.1\r\nContent-Length: 15\r\n\r\n{\"x\":1"
            let r2 = try HTTPServer.parse(Data(partialBody.utf8))
            check("incomplete body returns nil", r2 == nil)
        } catch {
            failed += 1
            fputs("FAIL: incomplete parse threw \(error)\n", stderr)
        }

        // Reject chunked requests and invalid or excessive lengths.
        expectBadRequest("rejects chunked", "POST /input/tap HTTP/1.1\r\nTransfer-Encoding: chunked\r\n\r\n0\r\n\r\n")
        expectBadRequest("rejects negative content-length", "POST /input/tap HTTP/1.1\r\nContent-Length: -1\r\n\r\n")
        expectBadRequest("rejects oversized body", "POST /input/tap HTTP/1.1\r\nContent-Length: \(HTTPServer.maxBodyBytes + 1)\r\n\r\n")
        expectBadRequest("rejects oversized header", String(repeating: "X", count: HTTPServer.maxHeaderBytes + 1))

        // Check the JSON error envelope.
        do {
            let resp = APIError.unsupported("no private API").response
            let obj = try JSONSerialization.jsonObject(with: resp.body) as? [String: Any]
            let err = obj?["error"] as? [String: String]
            check("error status", resp.status == 501)
            check("error payload", err?["code"] == "unsupported" && err?["message"] == "no private API")
        } catch {
            failed += 1
            fputs("FAIL: error payload threw \(error)\n", stderr)
        }

        print("iOS HTTPServerTests: \(passed) passed, \(failed) failed")
        if failed > 0 { exit(1) }
    }
}
