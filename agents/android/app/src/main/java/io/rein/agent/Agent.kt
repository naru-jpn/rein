package io.rein.agent

import android.app.UiAutomation
import android.content.Context
import android.graphics.Bitmap
import android.graphics.Rect
import android.hardware.display.DisplayManager
import android.os.Build
import android.os.ParcelFileDescriptor
import android.os.SystemClock
import android.provider.Settings
import android.util.DisplayMetrics
import android.util.JsonWriter
import android.view.Display
import android.view.InputDevice
import android.view.KeyEvent
import android.view.Surface
import android.view.accessibility.AccessibilityNodeInfo
import android.view.accessibility.AccessibilityWindowInfo
import java.io.ByteArrayOutputStream
import java.io.FileInputStream
import java.io.OutputStreamWriter
import kotlin.math.roundToInt
import org.json.JSONArray
import org.json.JSONObject

/** Android implementation of docs/agent-protocol.md. */
class Agent(private val context: Context, private val automation: UiAutomation) {

    /** The host checks the APK versionName against its expected agent version. */
    private val version: String = context.packageManager.getPackageInfo(context.packageName, 0).versionName ?: ""

    fun handle(req: Request): Response = when ("${req.method} ${req.path}") {
        "GET /status" -> Response.json(
            JSONObject().put("ready", true).put("platform", PLATFORM).put("agentVersion", version)
                .put("features", JSONArray().put("gesture").put("drawingOrder").put("windowLayer").apply {
                    if (Build.VERSION.SDK_INT >= 34) put("freshTree")
                }),
        )
        "GET /info" -> Response.json(info())
        "GET /screenshot" -> screenshot(req.query)
        "GET /tree" -> Response.jsonBytes(treeJson(req.query["visible"] == "1", req.query["fresh"]))
        "POST /input/tap" -> req.json().let { tap(it.num("x"), it.num("y")); Response.ok() }
        "POST /input/double-tap" -> req.json().let {
            tap(it.num("x"), it.num("y")); SystemClock.sleep(80); tap(it.num("x"), it.num("y")); Response.ok()
        }
        "POST /input/long-press" -> req.json().let {
            drag(it.num("x"), it.num("y"), it.num("x"), it.num("y"), it.optLong("durationMs", 1000)); Response.ok()
        }
        "POST /input/swipe" -> req.json().let {
            drag(it.num("fromX"), it.num("fromY"), it.num("toX"), it.num("toY"), it.optLong("durationMs", 300))
            Response.ok()
        }
        "POST /input/pinch" -> req.json().let {
            pinch(it.num("x"), it.num("y"), it.num("scale"), it.optLong("durationMs", 500)); Response.ok()
        }
        "POST /input/gesture" -> { play(GesturePlayer.parse(req.json())); Response.ok() }
        "POST /input/text" -> { typeText(req.json().str("text")); Response.ok() }
        "POST /input/clear" -> { setText(focusedInput(), ""); Response.ok() }
        "POST /input/key" -> { pressKey(req.json().str("key")); Response.ok() }
        "POST /app/launch" -> { launch(appId(req.json().str("appId")), fresh = true); Response.ok() }
        "POST /app/activate" -> { launch(appId(req.json().str("appId")), fresh = false); Response.ok() }
        "POST /app/terminate" -> { shell("am force-stop ${appId(req.json().str("appId"))}"); Response.ok() }
        "GET /app/state" -> Response.json(JSONObject().put("state", appState(appId(req.query["appId"] ?: ""))))
        "POST /app/open-url" -> req.json().let { openUrl(it.str("url"), it.optString("appId", "")); Response.ok() }
        "GET /orientation" -> Response.json(JSONObject().put("orientation", orientation()))
        "POST /orientation" -> { setOrientation(req.json().str("orientation")); Response.ok() }
        else -> throw ApiError.notFound("no route for ${req.method} ${req.path}")
    }

    // Device information and screen capture

    private fun display(): Display =
        context.getSystemService(DisplayManager::class.java).getDisplay(Display.DEFAULT_DISPLAY)

    private fun screenSize(): Pair<Int, Int> {
        val metrics = DisplayMetrics()
        @Suppress("DEPRECATION")
        display().getRealMetrics(metrics)
        return metrics.widthPixels to metrics.heightPixels
    }

    private fun info(): JSONObject {
        val (width, height) = screenSize()
        val name = Settings.Global.getString(context.contentResolver, Settings.Global.DEVICE_NAME) ?: ""
        return JSONObject()
            .put("platform", PLATFORM)
            .put("osVersion", Build.VERSION.RELEASE)
            .put("model", Build.MODEL)
            .put("name", name)
            .put(
                "screen",
                JSONObject().put("width", width).put("height", height).put("scale", 1),
            )
    }

    private fun screenshot(query: Map<String, String>): Response {
        val format = (query["format"] ?: "png").lowercase()
        val isJpeg = when (format) {
            "png" -> false
            "jpeg", "jpg" -> true
            else -> throw ApiError.badRequest("unknown format: $format (use png or jpeg)")
        }
        val quality = query["quality"]?.let {
            val q = it.toIntOrNull() ?: throw ApiError.badRequest("bad quality")
            if (q !in 1..100) throw ApiError.badRequest("quality must be in 1..100")
            q
        } ?: 75
        val scale = query["scale"]?.let {
            val s = it.toFloatOrNull() ?: throw ApiError.badRequest("bad scale")
            if (s <= 0f || s > 1f) throw ApiError.badRequest("scale must be in (0, 1]")
            s
        } ?: 1f
        val hasRegion = listOf("x", "y", "w", "h").any { it in query }
        val raw = automation.takeScreenshot() ?: throw ApiError.internalError("takeScreenshot returned null")
        var cur = raw
        try {
            if (hasRegion) {
                val x = query.qnum("x")
                val y = query.qnum("y")
                val w = query.qnum("w")
                val h = query.qnum("h")
                if (w <= 0f || h <= 0f) throw ApiError.badRequest("w and h must be positive")
                val bounds = Rect(0, 0, cur.width, cur.height)
                val req = Rect(x.roundToInt(), y.roundToInt(), (x + w).roundToInt(), (y + h).roundToInt())
                if (!req.intersect(bounds) || req.isEmpty) {
                    throw ApiError.badRequest("region is outside the screen")
                }
                if (req != bounds) {
                    val cropped = Bitmap.createBitmap(cur, req.left, req.top, req.width(), req.height())
                    if (cropped !== cur) {
                        cur.recycle()
                        cur = cropped
                    }
                }
            }
            if (scale < 1f) {
                val sw = maxOf(1, (cur.width * scale).roundToInt())
                val sh = maxOf(1, (cur.height * scale).roundToInt())
                val scaled = Bitmap.createScaledBitmap(cur, sw, sh, true)
                if (scaled !== cur) {
                    cur.recycle()
                    cur = scaled
                }
            }
            val out = ByteArrayOutputStream()
            if (isJpeg) {
                cur.compress(Bitmap.CompressFormat.JPEG, quality, out)
                return Response.jpeg(out.toByteArray())
            }
            cur.compress(Bitmap.CompressFormat.PNG, 100, out)
            return Response.png(out.toByteArray())
        } finally {
            cur.recycle()
        }
    }

    private class TreeNode(
        val drawingOrder: Int,
        val type: String,
        val role: String,
        val id: String?,
        val text: String,
        val label: String,
        val stateDescription: String,
        val left: Int,
        val top: Int,
        val width: Int,
        val height: Int,
        val enabled: Boolean,
        val visible: Boolean,
        val selected: Boolean,
        val focused: Boolean,
        val checked: Boolean,
        val pkg: String?,
        val clickable: Boolean,
        val checkable: Boolean,
        val scrollable: Boolean,
        val longClickable: Boolean,
        val password: Boolean,
        val hint: String?,
        val children: List<TreeNode>,
    )

    /** Serialize windows front to back directly to UTF-8 JSON. */
    private fun treeJson(visibleOnly: Boolean, fresh: String?): ByteArray {
        when (fresh) {
            null, "0" -> Unit
            "1" -> {
                if (Build.VERSION.SDK_INT < 34) throw ApiError.unsupported("Fresh trees require Android API 34")
                if (!automation.clearCache()) throw ApiError.internalError("Accessibility cache reset failed")
            }
            else -> throw ApiError.badRequest("fresh must be 0 or 1")
        }
        val roots = automation.windows.mapNotNull { window -> window.root?.let { it to window } }
            .ifEmpty { listOfNotNull(automation.rootInActiveWindow?.let { it to null }) }
        val out = ByteArrayOutputStream(8 * 1024)
        JsonWriter(OutputStreamWriter(out, Charsets.UTF_8)).use { w ->
            w.beginObject()
            w.name("type").value("hierarchy")
            if (fresh == "1") w.name("fresh").value(true)
            w.name("enabled").value(true)
            w.name("visible").value(false)
            w.name("frame").beginObject()
            w.name("x").value(0).name("y").value(0).name("width").value(0).name("height").value(0)
            w.endObject()
            w.name("children").beginArray()
            for ((root, window) in roots) {
                collectNode(root, 0, visibleOnly)?.let { writeNode(w, it, window) }
            }
            w.endArray()
            w.endObject()
        }
        return out.toByteArray()
    }

    private fun collectNode(n: AccessibilityNodeInfo, depth: Int, visibleOnly: Boolean): TreeNode? {
        val r = Rect().also { n.getBoundsInScreen(it) }
        val visible = n.isVisibleToUser && !r.isEmpty
        val children = if (depth < MAX_DEPTH && n.childCount > 0) {
            ArrayList<TreeNode>(n.childCount).apply {
                for (i in 0 until n.childCount) {
                    n.getChild(i)?.let { child ->
                        collectNode(child, depth + 1, visibleOnly)?.let { add(it) }
                    }
                }
            }
        } else {
            emptyList()
        }
        if (visibleOnly && !visible && children.isEmpty()) return null

        val type = n.className?.toString() ?: "android.view.View"
        val short = type.substringAfterLast('.')
        val text = if (!n.isShowingHintText) n.text?.toString() ?: "" else ""
        val label = n.contentDescription?.toString() ?: ""
        val stateDesc = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
            n.stateDescription?.toString() ?: ""
        } else {
            ""
        }
        val role = when {
            short.endsWith("EditText") || n.isEditable || n.isPassword -> "input"
            n.isCheckable -> "toggle"
            n.isClickable || n.isLongClickable -> "tap"
            n.isScrollable -> "scroll"
            text.isNotEmpty() || label.isNotEmpty() -> "text"
            else -> ""
        }
        return TreeNode(
            drawingOrder = n.drawingOrder,
            type = type,
            role = role,
            id = n.viewIdResourceName,
            text = text,
            label = label,
            stateDescription = stateDesc,
            left = r.left,
            top = r.top,
            width = r.width(),
            height = r.height(),
            enabled = n.isEnabled,
            visible = visible,
            selected = n.isSelected,
            focused = n.isFocused,
            checked = n.isChecked,
            pkg = n.packageName?.toString(),
            clickable = n.isClickable,
            checkable = n.isCheckable,
            scrollable = n.isScrollable,
            longClickable = n.isLongClickable,
            password = n.isPassword,
            hint = if (n.isShowingHintText) n.hintText?.toString() else null,
            children = children,
        )
    }

    private fun writeNode(w: JsonWriter, n: TreeNode, window: AccessibilityWindowInfo? = null) {
        w.beginObject()
        if (window != null) {
            w.name("window").beginObject()
            w.name("id").value(window.id)
            w.name("layer").value(window.layer)
            w.name("type").value(window.type)
            if (Build.VERSION.SDK_INT >= 30) w.name("displayId").value(window.displayId)
            w.name("active").value(window.isActive)
            w.name("focused").value(window.isFocused)
            w.endObject()
        }
        w.name("drawingOrder").value(n.drawingOrder)
        w.name("type").value(n.type)
        w.name("enabled").value(n.enabled)
        w.name("visible").value(n.visible)
        w.name("frame").beginObject()
        w.name("x").value(n.left).name("y").value(n.top).name("width").value(n.width).name("height").value(n.height)
        w.endObject()
        if (n.role.isNotEmpty()) w.name("role").value(n.role)
        n.id?.let { w.name("id").value(it) }
        if (n.text.isNotEmpty()) w.name("text").value(n.text)
        if (n.label.isNotEmpty()) w.name("label").value(n.label)
        if (n.stateDescription.isNotEmpty()) w.name("value").value(n.stateDescription)
        if (n.selected) w.name("selected").value(true)
        if (n.focused) w.name("focused").value(true)
        if (n.checked) w.name("checked").value(true)
        val hasAttrs = n.pkg != null || n.clickable || n.checkable || n.checked ||
            n.scrollable || n.longClickable || n.password || n.hint != null || n.stateDescription.isNotEmpty()
        if (hasAttrs) {
            w.name("attrs").beginObject()
            n.pkg?.let { w.name("package").value(it) }
            if (n.clickable) w.name("clickable").value("true")
            if (n.checkable) w.name("checkable").value("true")
            if (n.checked) w.name("checked").value("true")
            if (n.scrollable) w.name("scrollable").value("true")
            if (n.longClickable) w.name("longClickable").value("true")
            if (n.password) w.name("password").value("true")
            n.hint?.let { w.name("hint").value(it) }
            if (n.stateDescription.isNotEmpty()) w.name("stateDescription").value(n.stateDescription)
            w.endObject()
        }
        if (n.children.isNotEmpty()) {
            w.name("children").beginArray()
            for (c in n.children) writeNode(w, c)
            w.endArray()
        }
        w.endObject()
    }

    // Input
    // Replay every touch as one or more pointer paths.

    private fun inject(event: android.view.InputEvent) {
        if (!automation.injectInputEvent(event, true)) {
            throw ApiError.internalError("injectInputEvent failed")
        }
    }

    private fun play(paths: List<List<TimedPoint>>) = GesturePlayer(::inject).play(paths)

    private fun tap(x: Float, y: Float) = play(listOf(listOf(TimedPoint(x, y, 0))))

    /** Drag one finger over durationMs. Identical endpoints produce a long press. */
    private fun drag(x0: Float, y0: Float, x1: Float, y1: Float, durationMs: Long) =
        play(listOf(listOf(TimedPoint(x0, y0, 0), TimedPoint(x1, y1, maxOf(durationMs, 1L)))))

    /**
     * Spread two fingers around the center to zoom in, or close them to zoom out.
     * Choose spacing relative to screen width. ScaleGestureDetector may ignore
     * a pinch if the initial span falls below its minimum (about 27 mm).
     */
    private fun pinch(cx: Float, cy: Float, scale: Float, durationMs: Long) {
        if (scale <= 0f) throw ApiError.badRequest("scale must be positive")
        val width = screenSize().first.toFloat()
        val room = 2 * minOf(cx, width - cx) * 0.95f // Leave room on both sides.
        val wide = minOf(width * 0.8f, room).coerceAtLeast(20f)
        val (startGap, endGap) = if (scale >= 1f) (wide / scale) to wide else wide to (wide * scale)
        val t = maxOf(durationMs, 100L)
        val paths = listOf(-1f, 1f).map { side ->
            listOf(
                TimedPoint(cx + side * startGap / 2, cy, 0),
                TimedPoint(cx + side * endGap / 2, cy, t),
            )
        }
        play(paths)
    }

    /** Append text with ACTION_SET_TEXT, bypassing the keyboard. */
    private fun typeText(text: String) {
        val focused = focusedInput()
        val current = if (focused.isShowingHintText) "" else focused.text?.toString() ?: ""
        setText(focused, current + text)
    }

    private fun focusedInput(): AccessibilityNodeInfo =
        automation.findFocus(AccessibilityNodeInfo.FOCUS_INPUT)
            ?: throw ApiError.badRequest("no focused input field; tap a text field first")

    private fun setText(field: AccessibilityNodeInfo, text: String) {
        val args = Bundle().apply {
            putCharSequence(AccessibilityNodeInfo.ACTION_ARGUMENT_SET_TEXT_CHARSEQUENCE, text)
        }
        if (!field.performAction(AccessibilityNodeInfo.ACTION_SET_TEXT, args)) {
            throw ApiError.internalError("the focused element does not accept text")
        }
    }

    private fun pressKey(key: String) {
        val code = when (key) {
            "home" -> KeyEvent.KEYCODE_HOME
            "back" -> KeyEvent.KEYCODE_BACK
            "enter" -> KeyEvent.KEYCODE_ENTER
            "volumeUp" -> KeyEvent.KEYCODE_VOLUME_UP
            "volumeDown" -> KeyEvent.KEYCODE_VOLUME_DOWN
            "appSwitch" -> KeyEvent.KEYCODE_APP_SWITCH
            "delete" -> KeyEvent.KEYCODE_DEL
            else -> throw ApiError.unsupported("unsupported key: $key")
        }
        val now = SystemClock.uptimeMillis()
        inject(KeyEvent(now, now, KeyEvent.ACTION_DOWN, code, 0).apply { source = InputDevice.SOURCE_KEYBOARD })
        inject(KeyEvent(now, SystemClock.uptimeMillis(), KeyEvent.ACTION_UP, code, 0).apply { source = InputDevice.SOURCE_KEYBOARD })
    }

    // Apps

    /**
     * Start the launcher activity.
     * A fresh launch stops the app and clears its task stack.
     * Otherwise bring the current task forward.
     */
    private fun launch(pkg: String, fresh: Boolean) {
        val component = shell("cmd package resolve-activity --brief -c android.intent.category.LAUNCHER $pkg")
            .lines().map { it.trim() }.lastOrNull { it.contains('/') }
            ?: throw ApiError.notFound("no launchable activity for $pkg")
        val flags = if (fresh) "-S --activity-clear-task" else ""
        val out = shell("am start -W $flags -n $component")
        if (out.contains("Error")) throw ApiError.internalError(out.trim())
    }

    /** Open url with ACTION_VIEW, optionally restricted to pkg. */
    private fun openUrl(url: String, pkg: String) {
        validateUrl(url)
        val target = if (pkg.isEmpty()) "" else " -p ${appId(pkg)}"
        val out = shell("am start -W -a android.intent.action.VIEW -d $url$target")
        if (out.contains("unable to resolve")) throw ApiError.notFound("no app can open $url")
        if (out.contains("Error")) throw ApiError.internalError(out.trim())
    }

    private fun appState(pkg: String): String {
        if (shell("pidof $pkg").isBlank()) return "notRunning"
        val top = automation.rootInActiveWindow?.packageName?.toString()
        return if (top == pkg) "foreground" else "background"
    }

    // Orientation

    private fun orientation(): String {
        val r = display().rotation
        return ROTATIONS.entries.first { it.value == r }.key
    }

    /** Request rotation. A locked app can ignore it without reporting an error. */
    private fun setOrientation(name: String) {
        val r = ROTATIONS[name]
            ?: throw ApiError.badRequest("unknown orientation: $name (one of ${ROTATIONS.keys.joinToString()})")
        if (!automation.setRotation(r)) throw ApiError.internalError("setRotation failed")
        // Bound the wait in case the app never rotates.
        val deadline = SystemClock.uptimeMillis() + 2000
        while (display().rotation != r && SystemClock.uptimeMillis() < deadline) SystemClock.sleep(50)
    }

    /** Validate appID as a package name. */
    private fun appId(id: String): String {
        if (!id.matches(Regex("[A-Za-z0-9._]+"))) throw ApiError.badRequest("bad appId: $id")
        return id
    }

    /** Execute with shell privileges and read standard output. */
    private fun shell(cmd: String): String {
        val pfd: ParcelFileDescriptor = automation.executeShellCommand(cmd)
        return FileInputStream(pfd.fileDescriptor).use { it.readBytes().toString(Charsets.UTF_8) }
            .also { pfd.close() }
    }

    private fun JSONObject.num(key: String): Float {
        if (!has(key)) throw ApiError.badRequest("missing \"$key\"")
        return getDouble(key).toFloat()
    }

    private fun JSONObject.str(key: String): String =
        optString(key, "").ifEmpty { throw ApiError.badRequest("missing \"$key\"") }

    private fun Map<String, String>.qnum(key: String): Float =
        get(key)?.toFloatOrNull() ?: throw ApiError.badRequest("missing or bad \"$key\"")

    companion object {
        const val PLATFORM = "android"
        const val MAX_DEPTH = 128

        /** Reject whitespace and control characters in shell URLs. */
        internal fun validateUrl(url: String) {
            if (url.any { it.isWhitespace() || it.isISOControl() } || !url.contains(':')) {
                throw ApiError.badRequest("bad url: $url")
            }
        }

        /** Map protocol orientation names to display rotations. */
        val ROTATIONS = mapOf(
            "portrait" to Surface.ROTATION_0,
            "landscapeLeft" to Surface.ROTATION_90,
            "portraitUpsideDown" to Surface.ROTATION_180,
            "landscapeRight" to Surface.ROTATION_270,
        )
    }
}

private typealias Bundle = android.os.Bundle
