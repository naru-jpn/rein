package io.rein.agent

import java.io.ByteArrayInputStream
import org.json.JSONObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertThrows
import org.junit.Test

class HttpTest {

    private val server = HttpServer(7100) { Response.ok() }

    private fun parse(raw: String): Request =
        server.readRequest(ByteArrayInputStream(raw.toByteArray(Charsets.UTF_8)))

    @Test
    fun parsesGetWithEncodedQuery() {
        val req = parse("GET /tree?visible=1&app=com.example%20app HTTP/1.1\r\nHost: agent\r\n\r\n")
        assertEquals("GET", req.method)
        assertEquals("/tree", req.path)
        assertEquals("1", req.query["visible"])
        assertEquals("com.example app", req.query["app"])
        assertEquals(0, req.body.size)
    }

    @Test
    fun parsesPostWithJsonBody() {
        val body = """{"x":10,"y":20}"""
        val req = parse("POST /input/tap HTTP/1.1\r\nContent-Length: ${body.length}\r\n\r\n$body")
        assertEquals("POST", req.method)
        assertEquals("/input/tap", req.path)
        val obj = req.json()
        assertEquals(10, obj.getInt("x"))
        assertEquals(20, obj.getInt("y"))
    }

    @Test
    fun rejectsChunkedTransferEncoding() {
        val err = assertThrows(ApiError::class.java) {
            parse("POST /input/tap HTTP/1.1\r\nTransfer-Encoding: chunked\r\n\r\n0\r\n\r\n")
        }
        assertEquals(400, err.status)
        assertEquals("bad_request", err.code)
    }

    @Test
    fun rejectsNegativeAndOversizedContentLength() {
        val neg = assertThrows(ApiError::class.java) {
            parse("POST /input/tap HTTP/1.1\r\nContent-Length: -5\r\n\r\n")
        }
        assertEquals(400, neg.status)

        val huge = assertThrows(ApiError::class.java) {
            parse("POST /input/tap HTTP/1.1\r\nContent-Length: ${HttpServer.MAX_BODY + 1}\r\n\r\n")
        }
        assertEquals(400, huge.status)
    }

    @Test
    fun encodesApiErrorResponse() {
        val resp = ApiError.unsupported("no gesture").toResponse()
        assertEquals(501, resp.status)
        val obj = JSONObject(String(resp.body, Charsets.UTF_8)).getJSONObject("error")
        assertEquals("unsupported", obj.getString("code"))
        assertEquals("no gesture", obj.getString("message"))
    }

    @Test
    fun rejectsWhitespaceAndControlCharsInOpenUrl() {
        Agent.validateUrl("https://example.com/path?a=1")
        for (bad in listOf("https://example.com/a b", "https://example.com/\nfoo", "https://example.com/\u0000", "noscheme")) {
            val err = assertThrows(ApiError::class.java) { Agent.validateUrl(bad) }
            assertEquals("url $bad", 400, err.status)
        }
    }
}
