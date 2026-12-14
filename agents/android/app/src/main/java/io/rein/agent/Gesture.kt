package io.rein.agent

import android.os.SystemClock
import android.view.InputDevice
import android.view.InputEvent
import android.view.MotionEvent
import org.json.JSONObject

/** One pointer sample, with t in milliseconds since gesture start. */
data class TimedPoint(val x: Float, val y: Float, val t: Long)

/**
 * Inject the pointer paths from POST /input/gesture as MotionEvents.
 *
 * Press at the first sample and interpolate linearly until the last sample.
 * Lift each finger at its final timestamp. Pointer indices follow contact order
 * and shift as fingers leave the screen.
 */
class GesturePlayer(private val inject: (InputEvent) -> Unit) {

    fun play(paths: List<List<TimedPoint>>) {
        val end = paths.maxOf { it.last().t }
        // Include every explicit timestamp as well as the periodic samples.
        val times = sortedSetOf<Long>()
        paths.forEach { p -> p.forEach { times.add(it.t) } }
        var t = 0L
        while (t < end) { times.add(t); t += STEP_MS }

        val active = mutableListOf<Int>() // Active path indices in touch-down order.
        val downTime = SystemClock.uptimeMillis()
        for (now in times) {
            val wait = downTime + now - SystemClock.uptimeMillis()
            if (wait > 0) SystemClock.sleep(wait)
            // Add new contacts.
            for (i in paths.indices) {
                if (paths[i].first().t == now && i !in active) {
                    active.add(i)
                    val action = if (active.size == 1) MotionEvent.ACTION_DOWN
                    else pointerAction(MotionEvent.ACTION_POINTER_DOWN, active.size - 1)
                    send(downTime, action, active, paths, now)
                }
            }
            // Update moving fingers.
            if (active.isNotEmpty()) send(downTime, MotionEvent.ACTION_MOVE, active, paths, now)
            // Release in reverse order so the remaining indices stay valid.
            for (i in paths.indices.reversed()) {
                if (paths[i].last().t == now && i in active) {
                    val idx = active.indexOf(i)
                    val action = if (active.size == 1) MotionEvent.ACTION_UP
                    else pointerAction(MotionEvent.ACTION_POINTER_UP, idx)
                    send(downTime, action, active, paths, now)
                    active.remove(i)
                }
            }
        }
    }

    private fun pointerAction(base: Int, index: Int) = base or (index shl MotionEvent.ACTION_POINTER_INDEX_SHIFT)

    private fun send(downTime: Long, action: Int, active: List<Int>, paths: List<List<TimedPoint>>, now: Long) {
        val props = Array(active.size) { k ->
            MotionEvent.PointerProperties().apply { id = active[k]; toolType = MotionEvent.TOOL_TYPE_FINGER }
        }
        val coords = Array(active.size) { k ->
            val (x, y) = position(paths[active[k]], now)
            MotionEvent.PointerCoords().apply { this.x = x; this.y = y; pressure = 1f; size = 1f }
        }
        val e = MotionEvent.obtain(
            downTime, SystemClock.uptimeMillis(), action, active.size, props, coords,
            0, 0, 1f, 1f, 0, 0, InputDevice.SOURCE_TOUCHSCREEN, 0,
        )
        try { inject(e) } finally { e.recycle() }
    }

    companion object {
        const val STEP_MS = 10L
        const val MAX_POINTERS = 10
        const val MAX_DURATION_MS = 60_000L

        /** Interpolate the position between neighboring samples. */
        fun position(path: List<TimedPoint>, now: Long): Pair<Float, Float> {
            if (now <= path.first().t) return path.first().x to path.first().y
            for (k in 1 until path.size) {
                val a = path[k - 1]
                val b = path[k]
                if (now <= b.t) {
                    val f = if (b.t == a.t) 1f else (now - a.t).toFloat() / (b.t - a.t)
                    return (a.x + (b.x - a.x) * f) to (a.y + (b.y - a.y) * f)
                }
            }
            return path.last().x to path.last().y
        }

        /** Parse and validate the pointers array. */
        fun parse(body: JSONObject): List<List<TimedPoint>> {
            val pointers = body.optJSONArray("pointers")
                ?: throw ApiError.badRequest("missing \"pointers\"")
            if (pointers.length() !in 1..MAX_POINTERS) {
                throw ApiError.badRequest("need 1 to $MAX_POINTERS pointers")
            }
            return (0 until pointers.length()).map { i ->
                val path = pointers.getJSONObject(i).optJSONArray("path")
                if (path == null || path.length() == 0) throw ApiError.badRequest("pointer $i has an empty path")
                (0 until path.length()).map { j ->
                    val p = path.getJSONObject(j)
                    TimedPoint(p.getDouble("x").toFloat(), p.getDouble("y").toFloat(), p.optLong("t", 0))
                }.also { pts ->
                    pts.forEachIndexed { j, p ->
                        if (p.t < 0 || p.t > MAX_DURATION_MS) throw ApiError.badRequest("t out of range")
                        if (j > 0 && p.t < pts[j - 1].t) throw ApiError.badRequest("t must not decrease")
                    }
                }
            }
        }
    }
}
