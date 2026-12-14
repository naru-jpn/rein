package io.rein.agent

import android.accessibilityservice.AccessibilityServiceInfo
import android.app.Instrumentation
import android.app.UiAutomation
import android.os.Bundle
import android.util.Log

/**
 * Start with am instrument -w -e port 7100 io.rein.agent/.AgentInstrumentation.
 * UiAutomation requires the -w flag.
 *
 * Keep instrumentation alive by serving HTTP in onStart.
 * Closing the attached instrumentation stream ends the process.
 */
class AgentInstrumentation : Instrumentation() {
    private var port = DEFAULT_PORT

    override fun onCreate(arguments: Bundle?) {
        super.onCreate(arguments)
        arguments?.getString("port")?.toIntOrNull()?.let { port = it }
        start() // Run onStart on a dedicated thread.
    }

    override fun onStart() {
        super.onStart()
        val automation = getUiAutomation(UiAutomation.FLAG_DONT_SUPPRESS_ACCESSIBILITY_SERVICES)
        // Request all windows, including system dialogs.
        automation.serviceInfo = automation.serviceInfo.apply {
            flags = flags or AccessibilityServiceInfo.FLAG_RETRIEVE_INTERACTIVE_WINDOWS or
                AccessibilityServiceInfo.FLAG_INCLUDE_NOT_IMPORTANT_VIEWS or
                AccessibilityServiceInfo.FLAG_REPORT_VIEW_IDS
        }
        val agent = Agent(context, automation)
        Log.i(HttpServer.TAG, "rein agent listening on 127.0.0.1:$port")
        sendStatus(0, Bundle().apply { putString("rein", "listening on $port") })
        try {
            HttpServer(port, agent::handle).serveForever()
        } catch (e: Exception) {
            Log.e(HttpServer.TAG, "server stopped", e)
            finish(1, Bundle().apply { putString("error", e.toString()) })
        }
    }

    companion object {
        const val DEFAULT_PORT = 7100
    }
}
