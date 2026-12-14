package io.rein.fixture

import android.app.Activity
import android.content.Context
import android.os.Bundle
import android.view.MotionEvent
import android.view.ScaleGestureDetector
import android.view.View
import android.content.Intent
import android.view.Gravity
import android.widget.Button
import android.widget.EditText
import android.widget.LinearLayout
import android.widget.FrameLayout
import android.widget.TextView
import java.util.Locale

/**
 * Report touch events both on screen and in the content description.
 * The fixture tracks active and peak touches, total touch-downs,
 * pinch scale and focus, and the final lift position.
 * The E2E tests read this line from the UI hierarchy.
 */
class TouchPadActivity : Activity() {
    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        val status = TextView(this).apply {
            id = View.generateViewId()
            textSize = 14f
            setPadding(24, 120, 24, 24)
        }
        val pad = TouchPad(this) { s ->
            status.text = s
            status.contentDescription = s
        }
        // Open the detail screen to exercise back navigation.
        val next = Button(this).apply {
            text = "Next"
            isAllCaps = false // Preserve the displayed spelling in accessibility output.
            setOnClickListener { startActivity(Intent(this@TouchPadActivity, DetailActivity::class.java)) }
        }
        setContentView(FrameLayout(this).apply {
            addView(pad, FrameLayout.LayoutParams.MATCH_PARENT, FrameLayout.LayoutParams.MATCH_PARENT)
            addView(status, FrameLayout.LayoutParams.MATCH_PARENT, FrameLayout.LayoutParams.WRAP_CONTENT)
            addView(next, FrameLayout.LayoutParams(
                FrameLayout.LayoutParams.WRAP_CONTENT, FrameLayout.LayoutParams.WRAP_CONTENT,
                Gravity.BOTTOM or Gravity.CENTER_HORIZONTAL,
            ).apply { bottomMargin = 160 })
        })
    }
}

/** The detail-page marker identifies this destination. */
class DetailActivity : Activity() {
    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        // Provide a stable marker and an editable field.
        setContentView(LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            gravity = Gravity.CENTER
            addView(TextView(context).apply {
                text = "detail-page"
                textSize = 24f
                gravity = Gravity.CENTER
            })
            addView(EditText(context).apply { hint = "input" }, LinearLayout.LayoutParams(600, -2))
        })
    }
}

private class TouchPad(context: Context, private val report: (String) -> Unit) : View(context) {
    private var max = 0
    private var downs = 0
    private var scale = 1f
    private var focus = "-"
    private var up = "-"

    private val detector = ScaleGestureDetector(context, object : ScaleGestureDetector.SimpleOnScaleGestureListener() {
        override fun onScale(d: ScaleGestureDetector): Boolean {
            scale *= d.scaleFactor
            focus = onScreen(d.focusX, d.focusY)
            return true
        }
    })

    init {
        post { emit(0) }
    }

    override fun onTouchEvent(e: MotionEvent): Boolean {
        detector.onTouchEvent(e)
        when (e.actionMasked) {
            MotionEvent.ACTION_DOWN, MotionEvent.ACTION_POINTER_DOWN -> {
                downs++
                max = maxOf(max, e.pointerCount)
            }
            MotionEvent.ACTION_UP, MotionEvent.ACTION_POINTER_UP -> {
                up = onScreen(e.getX(e.actionIndex), e.getY(e.actionIndex))
            }
        }
        val touching = when (e.actionMasked) {
            MotionEvent.ACTION_UP, MotionEvent.ACTION_CANCEL -> 0
            MotionEvent.ACTION_POINTER_UP -> e.pointerCount - 1
            else -> e.pointerCount
        }
        emit(touching)
        return true
    }

    /** Convert local coordinates to screen coordinates for assertions. */
    private fun onScreen(x: Float, y: Float): String {
        val origin = IntArray(2)
        getLocationOnScreen(origin)
        return "${(x + origin[0]).toInt()},${(y + origin[1]).toInt()}"
    }

    private fun emit(touching: Int) {
        report(String.format(Locale.US, "touches=%d max=%d downs=%d scale=%.2f focus=%s up=%s",
            touching, max, downs, scale, focus, up))
    }
}
