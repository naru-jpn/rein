package io.rein.agent

import java.io.BufferedInputStream
import java.io.ByteArrayOutputStream
import java.io.InputStream
import java.net.InetAddress
import java.net.ServerSocket
import java.net.Socket
import java.net.SocketTimeoutException
import java.net.URLDecoder
import java.util.concurrent.Executors
import org.json.JSONObject

/** Incoming HTTP request. */
class Request(
    val method: String,
    val path: String,
    val query: Map<String, String>,
    val body: ByteArray,
    val keepAlive: Boolean = true,
) {
    /** Decode an empty body as an empty JSON object. */
    fun json(): JSONObject =
        if (body.isEmpty()) JSONObject()
        else try {
            JSONObject(String(body, Charsets.UTF_8))
        } catch (e: Exception) {
            throw ApiError.badRequest("body is not a JSON object")
        }
}

/** Outgoing HTTP response. */
class Response(val status: Int, val contentType: String, val body: ByteArray) {
    companion object {
        fun json(obj: Any, status: Int = 200) =
            jsonBytes(obj.toString().toByteArray(Charsets.UTF_8), status)
        fun jsonBytes(data: ByteArray, status: Int = 200) =
            Response(status, "application/json; charset=utf-8", data)
        fun ok() = json(JSONObject())
        fun png(data: ByteArray) = Response(200, "image/png", data)
        fun jpeg(data: ByteArray) = Response(200, "image/jpeg", data)
    }
}

/** Error defined in docs/agent-protocol.md. */
class ApiError(val status: Int, val code: String, message: String) : Exception(message) {
    fun toResponse() = Response.json(
        JSONObject().put("error", JSONObject().put("code", code).put("message", message ?: "")),
        status,
    )

    companion object {
        fun badRequest(message: String) = ApiError(400, "bad_request", message)
        fun notFound(message: String) = ApiError(404, "not_found", message)
        fun unsupported(message: String) = ApiError(501, "unsupported", message)
        fun internalError(message: String) = ApiError(500, "internal", message)
    }
}

/**
 * HTTP/1.1 server with persistent connections.
 * Accept connections concurrently but serialize handler calls.
 * Bind only to loopback. The host reaches this socket through ADB.
 */
class HttpServer(private val port: Int, private val handler: (Request) -> Response) {
    private val handlerLock = Any()
    private val pool = Executors.newCachedThreadPool()

    fun serveForever() {
        ServerSocket(port, 16, InetAddress.getByName("127.0.0.1")).use { server ->
            while (true) {
                val socket = server.accept()
                pool.execute {
                    try {
                        handle(socket)
                    } catch (e: Exception) {
                        android.util.Log.w(TAG, "connection failed", e)
                    } finally {
                        runCatching { socket.close() }
                    }
                }
            }
        }
    }

    private fun handle(socket: Socket) {
        socket.soTimeout = 30_000
        socket.tcpNoDelay = true
        val input = BufferedInputStream(socket.getInputStream())
        val out = socket.getOutputStream()
        while (true) {
            val req = try {
                readRequestOrEof(input) ?: return
            } catch (e: SocketTimeoutException) {
                return
            } catch (e: ApiError) {
                writeResponse(out, e.toResponse(), keepAlive = false)
                return
            }
            val response = try {
                synchronized(handlerLock) { handler(req) }
            } catch (e: ApiError) {
                e.toResponse()
            } catch (e: Exception) {
                android.util.Log.e(TAG, "handler failed", e)
                ApiError.internalError("${e.javaClass.simpleName}: ${e.message}").toResponse()
            }
            writeResponse(out, response, keepAlive = req.keepAlive)
            if (!req.keepAlive) return
        }
    }

    private fun writeResponse(out: java.io.OutputStream, response: Response, keepAlive: Boolean) {
        val connHeader = if (keepAlive) "keep-alive" else "close"
        val head = "HTTP/1.1 ${response.status} ${reason(response.status)}\r\n" +
            "Content-Type: ${response.contentType}\r\n" +
            "Content-Length: ${response.body.size}\r\n" +
            "Connection: $connHeader\r\n\r\n"
        out.write(head.toByteArray(Charsets.US_ASCII))
        out.write(response.body)
        out.flush()
    }

    internal fun readRequest(input: InputStream): Request =
        readRequestOrEof(input) ?: throw ApiError.badRequest("empty request")

    private fun readRequestOrEof(input: InputStream): Request? {
        val requestLine = readLine(input) ?: return null
        val parts = requestLine.split(" ")
        if (parts.size < 2) throw ApiError.badRequest("bad request line")
        val version = if (parts.size >= 3) parts[2] else "HTTP/1.1"
        var keepAlive = !version.equals("HTTP/1.0", ignoreCase = true)
        var length = 0
        while (true) {
            val line = readLine(input) ?: break
            if (line.isEmpty()) break
            val colon = line.indexOf(':')
            if (colon > 0) {
                val name = line.substring(0, colon).trim()
                val value = line.substring(colon + 1).trim()
                if (name.equals("transfer-encoding", ignoreCase = true) && !value.equals("identity", ignoreCase = true)) {
                    throw ApiError.badRequest("Transfer-Encoding is not supported; send Content-Length")
                }
                if (name.equals("content-length", ignoreCase = true)) {
                    length = value.toIntOrNull()?.takeIf { it >= 0 }
                        ?: throw ApiError.badRequest("bad Content-Length")
                }
                if (name.equals("connection", ignoreCase = true)) {
                    val lower = value.lowercase()
                    if ("close" in lower) keepAlive = false
                    else if ("keep-alive" in lower) keepAlive = true
                }
            }
        }
        if (length > MAX_BODY) throw ApiError.badRequest("body too large")
        val body = ByteArray(length)
        var read = 0
        while (read < length) {
            val n = input.read(body, read, length - read)
            if (n < 0) throw ApiError.badRequest("truncated body")
            read += n
        }
        val target = parts[1]
        val q = target.indexOf('?')
        val path = if (q >= 0) target.substring(0, q) else target
        val query = mutableMapOf<String, String>()
        if (q >= 0) {
            for (kv in target.substring(q + 1).split("&")) {
                if (kv.isEmpty()) continue
                val eq = kv.indexOf('=')
                val k = if (eq >= 0) kv.substring(0, eq) else kv
                val v = if (eq >= 0) kv.substring(eq + 1) else ""
                query[URLDecoder.decode(k, "UTF-8")] = URLDecoder.decode(v, "UTF-8")
            }
        }
        return Request(parts[0], path, query, body, keepAlive)
    }

    private fun readLine(input: InputStream): String? {
        val buf = ByteArrayOutputStream()
        while (true) {
            val b = input.read()
            if (b < 0) return if (buf.size() == 0) null else buf.toString("US-ASCII")
            if (b == '\n'.code) break
            if (b != '\r'.code) buf.write(b)
            if (buf.size() > 16 * 1024) throw ApiError.badRequest("header line too long")
        }
        return buf.toString("US-ASCII")
    }

    private fun reason(status: Int) = when (status) {
        200 -> "OK"; 400 -> "Bad Request"; 404 -> "Not Found"; 501 -> "Not Implemented"
        else -> "Internal Server Error"
    }

    companion object {
        const val TAG = "ReinAgent"
        const val MAX_BODY = 16 * 1024 * 1024
    }
}
