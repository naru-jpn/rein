package io.rein.agent

import org.json.JSONObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertThrows
import org.junit.Test

class GestureTest {

    @Test
    fun interpolatesPositionAlongPath() {
        val path = listOf(
            TimedPoint(100f, 200f, 100),
            TimedPoint(200f, 400f, 300),
            TimedPoint(200f, 400f, 500),
        )
        assertEquals(100f to 200f, GesturePlayer.position(path, 0))
        assertEquals(150f to 300f, GesturePlayer.position(path, 200))
        assertEquals(200f to 400f, GesturePlayer.position(path, 400))
        assertEquals(200f to 400f, GesturePlayer.position(path, 900))
    }

    @Test
    fun parsesValidMultiPointerGesture() {
        val body = JSONObject(
            """{"pointers":[
                {"path":[{"x":10,"y":20,"t":0},{"x":30,"y":40,"t":500}]},
                {"path":[{"x":50,"y":60,"t":100}]}
            ]}""",
        )
        val paths = GesturePlayer.parse(body)
        assertEquals(2, paths.size)
        assertEquals(TimedPoint(30f, 40f, 500), paths[0][1])
        assertEquals(TimedPoint(50f, 60f, 100), paths[1][0])
    }

    @Test
    fun rejectsInvalidGestures() {
        val badPayloads = listOf(
            """{}""",
            """{"pointers":[]}""",
            """{"pointers":[{"path":[]}]}""",
            """{"pointers":[{"path":[{"x":0,"y":0,"t":-1}]}]}""",
            """{"pointers":[{"path":[{"x":0,"y":0,"t":60001}]}]}""",
            """{"pointers":[{"path":[{"x":0,"y":0,"t":200},{"x":10,"y":10,"t":100}]}]}""",
        )
        for (raw in badPayloads) {
            val err = assertThrows(ApiError::class.java) {
                GesturePlayer.parse(JSONObject(raw))
            }
            assertEquals("payload $raw", 400, err.status)
            assertEquals("bad_request", err.code)
        }
    }
}
