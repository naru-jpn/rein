import Foundation
import Network

/// Incoming HTTP request.
struct Request {
    let method: String
    let path: String
    let query: [String: String]
    let body: Data

    /// Decode an empty request body as an empty dictionary.
    func json() throws -> [String: Any] {
        if body.isEmpty { return [:] }
        guard let obj = try? JSONSerialization.jsonObject(with: body) as? [String: Any] else {
            throw APIError.badRequest("body is not a JSON object")
        }
        return obj
    }
}

/// Outgoing HTTP response.
struct Response {
    let status: Int
    let contentType: String
    let body: Data

    static func json(_ obj: Any, status: Int = 200) -> Response {
        let data = (try? JSONSerialization.data(withJSONObject: obj)) ?? Data("{}".utf8)
        return Response(status: status, contentType: "application/json; charset=utf-8", body: data)
    }
    static let ok = json([String: Any]())
    static func png(_ data: Data) -> Response { Response(status: 200, contentType: "image/png", body: data) }
    static func jpeg(_ data: Data) -> Response { Response(status: 200, contentType: "image/jpeg", body: data) }
}

/// Error defined in docs/agent-protocol.md.
struct APIError: Error {
    let status: Int
    let code: String
    let message: String

    var response: Response {
        .json(["error": ["code": code, "message": message]], status: status)
    }

    static func badRequest(_ message: String) -> APIError { APIError(status: 400, code: "bad_request", message: message) }
    static func notFound(_ message: String) -> APIError { APIError(status: 404, code: "not_found", message: message) }
    static func unsupported(_ message: String) -> APIError { APIError(status: 501, code: "unsupported", message: message) }
    static func internalError(_ message: String) -> APIError { APIError(status: 500, code: "internal", message: message) }
}

/// Process HTTP/1.1 requests sequentially on persistent connections.
/// Serialize handlers on the main thread as required by XCTest.
/// Listen on loopback only. Physical devices are reached through usbmux.
final class HTTPServer {
    static let maxHeaderBytes = 64 * 1024
    static let maxBodyBytes = 16 * 1024 * 1024
    static let readTimeout: DispatchTimeInterval = .seconds(30)

    private let listener: NWListener
    private let queue = DispatchQueue(label: "rein.http")
    private let handler: (Request) -> Response

    init(port: UInt16, handler: @escaping (Request) -> Response) throws {
        let params = NWParameters.tcp
        params.requiredLocalEndpoint = .hostPort(host: "127.0.0.1", port: NWEndpoint.Port(rawValue: port)!)
        params.allowLocalEndpointReuse = true
        listener = try NWListener(using: params)
        self.handler = handler
    }

    func start() {
        listener.newConnectionHandler = { [weak self] conn in self?.accept(conn) }
        listener.stateUpdateHandler = { state in NSLog("rein agent listener: \(state)") }
        listener.start(queue: queue)
    }

    private struct ParsedHead {
        let method: String
        let path: String
        let query: [String: String]
        let contentLength: Int
        let bodyStart: Int
        let keepAlive: Bool
    }

    private func accept(_ conn: NWConnection) {
        conn.start(queue: queue)
        startReceive(conn, buffer: Data())
    }

    private func startReceive(_ conn: NWConnection, buffer: Data) {
        let timer = DispatchWorkItem { conn.cancel() }
        queue.asyncAfter(deadline: .now() + Self.readTimeout, execute: timer)
        if !buffer.isEmpty {
            processBuffer(conn, buf: buffer, head: nil, isComplete: false, error: nil, timeout: timer)
        } else {
            receive(conn, buffer: buffer, head: nil, timeout: timer)
        }
    }

    private func receive(_ conn: NWConnection, buffer: Data, head: ParsedHead?, timeout: DispatchWorkItem) {
        conn.receive(minimumIncompleteLength: 1, maximumLength: 1 << 20) { [weak self] data, _, isComplete, error in
            guard let self else { timeout.cancel(); return }
            var buf = buffer
            if let data { buf.append(data) }
            self.processBuffer(conn, buf: buf, head: head, isComplete: isComplete, error: error, timeout: timeout)
        }
    }

    private func processBuffer(_ conn: NWConnection, buf: Data, head: ParsedHead?, isComplete: Bool, error: NWError?, timeout: DispatchWorkItem) {
        do {
            let parsedHead: ParsedHead?
            if let h = head {
                parsedHead = h
            } else {
                parsedHead = try Self.parseHead(buf)
            }
            if let h = parsedHead, buf.count - h.bodyStart >= h.contentLength {
                timeout.cancel()
                let end = h.bodyStart + h.contentLength
                let body = buf.subdata(in: h.bodyStart..<end)
                let remaining = end < buf.count ? buf.subdata(in: end..<buf.count) : Data()
                let req = Request(method: h.method, path: h.path, query: h.query, body: body)
                // AgentTests keeps the main run loop active.
                let resp = DispatchQueue.main.sync { self.handler(req) }
                self.send(conn, resp, keepAlive: h.keepAlive, remaining: remaining)
            } else if isComplete || error != nil {
                timeout.cancel()
                if !buf.isEmpty {
                    self.send(conn, APIError.badRequest("incomplete HTTP request").response, keepAlive: false, remaining: Data())
                } else {
                    conn.cancel()
                }
            } else {
                self.receive(conn, buffer: buf, head: parsedHead, timeout: timeout)
            }
        } catch let e as APIError {
            timeout.cancel()
            self.send(conn, e.response, keepAlive: false, remaining: Data())
        } catch {
            timeout.cancel()
            conn.cancel()
        }
    }

    private func send(_ conn: NWConnection, _ resp: Response, keepAlive: Bool, remaining: Data) {
        let connHeader = keepAlive ? "keep-alive" : "close"
        var head = "HTTP/1.1 \(resp.status) \(Self.reason(resp.status))\r\n"
        head += "Content-Type: \(resp.contentType)\r\nContent-Length: \(resp.body.count)\r\nConnection: \(connHeader)\r\n\r\n"
        var out = Data(head.utf8)
        out.append(resp.body)
        conn.send(content: out, completion: .contentProcessed { [weak self] err in
            guard let self, keepAlive, err == nil else {
                conn.cancel()
                return
            }
            self.startReceive(conn, buffer: remaining)
        })
    }

    private static func reason(_ status: Int) -> String {
        switch status {
        case 200: return "OK"
        case 400: return "Bad Request"
        case 404: return "Not Found"
        case 501: return "Not Implemented"
        default: return "Internal Server Error"
        }
    }

    /// Return nil for incomplete headers and throw APIError for invalid data.
    private static func parseHead(_ data: Data) throws -> ParsedHead? {
        guard let headerEnd = data.range(of: Data("\r\n\r\n".utf8)) else {
            if data.count > maxHeaderBytes {
                throw APIError.badRequest("header too large")
            }
            return nil
        }
        if headerEnd.lowerBound > maxHeaderBytes {
            throw APIError.badRequest("header too large")
        }
        let head = String(decoding: data[..<headerEnd.lowerBound], as: UTF8.self)
        let lines = head.components(separatedBy: "\r\n")
        let parts = lines.first?.split(separator: " ").map(String.init) ?? []
        guard parts.count >= 2 else { throw APIError.badRequest("bad request line") }
        let version = parts.count >= 3 ? parts[2] : "HTTP/1.1"
        var keepAlive = version.uppercased() != "HTTP/1.0"
        var length = 0
        for line in lines.dropFirst() {
            let kv = line.split(separator: ":", maxSplits: 1).map { $0.trimmingCharacters(in: .whitespaces) }
            guard kv.count == 2 else { continue }
            let name = kv[0].lowercased(), value = kv[1]
            if name == "transfer-encoding", value.lowercased() != "identity" {
                throw APIError.badRequest("Transfer-Encoding is not supported; send Content-Length")
            }
            if name == "content-length" {
                guard let n = Int(value), n >= 0 else { throw APIError.badRequest("bad Content-Length") }
                length = n
            }
            if name == "connection" {
                let lower = value.lowercased()
                if lower.contains("close") { keepAlive = false }
                else if lower.contains("keep-alive") { keepAlive = true }
            }
        }
        if length > maxBodyBytes {
            throw APIError.badRequest("body too large")
        }
        let comps = URLComponents(string: parts[1])
        var query: [String: String] = [:]
        for item in comps?.queryItems ?? [] { query[item.name] = item.value ?? "" }
        return ParsedHead(
            method: parts[0],
            path: comps?.path ?? parts[1],
            query: query,
            contentLength: length,
            bodyStart: headerEnd.upperBound,
            keepAlive: keepAlive
        )
    }

    /// Wait for the entire body before returning a request. Reject malformed input.
    static func parse(_ data: Data) throws -> Request? {
        guard let h = try parseHead(data), data.count - h.bodyStart >= h.contentLength else { return nil }
        let body = data.subdata(in: h.bodyStart..<(h.bodyStart + h.contentLength))
        return Request(method: h.method, path: h.path, query: h.query, body: body)
    }
}
