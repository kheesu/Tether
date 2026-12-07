package io.github.kheesu.tether.ui

import android.graphics.Bitmap
import android.graphics.Canvas
import android.webkit.WebView
import androidx.compose.ui.geometry.Rect
import androidx.compose.ui.graphics.ImageBitmap
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.suspendCancellableCoroutine
import kotlinx.coroutines.withContext
import org.json.JSONObject
import io.github.kheesu.tether.net.Hub
import io.github.kheesu.tether.state.Store
import io.github.kheesu.tether.state.WebAnnotation
import io.github.kheesu.tether.state.WebAnnotationElement
import io.github.kheesu.tether.state.WebAnnotationRect
import io.github.kheesu.tether.state.timelineKey
import java.io.ByteArrayOutputStream
import java.util.UUID
import kotlin.coroutines.resume
import kotlin.math.roundToInt
import io.github.kheesu.tether.tr

private const val MAX_SCREENSHOT_SIDE = 1024

internal data class PendingPreviewCapture(
    val url: String,
    val viewportWidth: Int,
    val viewportHeight: Int,
    val dpr: Double,
    val bounds: WebAnnotationRect,
    val highlightPx: Rect,
    val element: WebAnnotationElement? = null,
    val ancestorSelector: String = "",
    val items: List<WebAnnotationElement> = emptyList(),
    val screenshotPng: ByteArray? = null,
    val thumbnail: ImageBitmap? = null,
)

internal sealed interface CaptureOutcome {
    data class Ready(val capture: PendingPreviewCapture) : CaptureOutcome
    data class Empty(val message: String) : CaptureOutcome
}

/** Captures element metadata + cropped PNG screenshot for a single tap in WebView pixel coordinates. */
internal suspend fun captureTapAnnotation(
    webView: WebView,
    pxX: Float,
    pxY: Float,
    fallbackUrl: String,
    webViewScale: Float,
    density: Float,
): CaptureOutcome {
    val js = buildHitJs(pxX, pxY, webView.width, webView.height, webViewScale)
    return captureAnnotation(webView, js, isRegion = false, fallbackUrl, webViewScale, density)
}

/** Captures region metadata + cropped PNG screenshot for a dragged rectangle in WebView pixel coordinates. */
internal suspend fun captureRegionAnnotation(
    webView: WebView,
    leftPx: Float,
    topPx: Float,
    widthPx: Float,
    heightPx: Float,
    fallbackUrl: String,
    webViewScale: Float,
    density: Float,
): CaptureOutcome {
    val js = buildRegionJs(leftPx, topPx, widthPx, heightPx, webView.width, webView.height, webViewScale)
    return captureAnnotation(webView, js, isRegion = true, fallbackUrl, webViewScale, density)
}

/** Uploads the cropped screenshot (if enabled) and appends the finalized annotation to [store]. */
internal suspend fun submitPreviewAnnotation(
    hub: Hub,
    store: Store,
    nodeId: String,
    sessionName: String,
    capture: PendingPreviewCapture,
    comment: String,
    includeScreenshot: Boolean,
): Int {
    val uploaded = if (includeScreenshot && capture.screenshotPng != null) {
        hub.uploadAttachment(nodeId, "annotation.png", "image/png", capture.screenshotPng)
    } else {
        null
    }
    store.addWebAnnotation(
        nodeId = nodeId,
        sessionName = sessionName,
        annotation = WebAnnotation(
            id = UUID.randomUUID().toString(),
            url = capture.url,
            viewportWidth = capture.viewportWidth,
            viewportHeight = capture.viewportHeight,
            dpr = capture.dpr,
            bounds = capture.bounds,
            element = capture.element,
            ancestorSelector = capture.ancestorSelector,
            items = capture.items,
            comment = comment.trim(),
            attachment = uploaded,
            includeScreenshot = uploaded != null,
            thumbnail = if (uploaded != null) capture.thumbnail else null,
        ),
    )
    return store.state.value.webAnnotations[timelineKey(nodeId, sessionName)]?.size ?: 1
}

private suspend fun captureAnnotation(
    webView: WebView,
    js: String,
    isRegion: Boolean,
    fallbackUrl: String,
    webViewScale: Float,
    density: Float,
): CaptureOutcome {
    val raw = evalJs(webView, js)
    if (raw.isNullOrBlank() || raw == "null") {
        return CaptureOutcome.Empty(tr("Nothing annotatable was hit, or the annotation script isn't injected in this page"))
    }
    val parsed = parseJsCapture(
        rawJson = raw,
        isRegion = isRegion,
        fallbackUrl = webView.url ?: fallbackUrl,
        viewW = webView.width.toFloat(),
        viewH = webView.height.toFloat(),
        fallbackScale = webViewScale,
        fallbackDpr = density.toDouble(),
    ) ?: return CaptureOutcome.Empty(tr("No page element hit"))

    val croppedBmp = captureWebViewBitmap(webView, parsed.highlightPx, density)
    val encoded = croppedBmp?.let { bmp ->
        withContext(Dispatchers.Default) {
            try {
                val out = ByteArrayOutputStream()
                bmp.compress(Bitmap.CompressFormat.PNG, 100, out)
                val bytes = out.toByteArray()
                bytes to decodeSampledBitmap(bytes, 256)
            } finally {
                bmp.recycle()
            }
        }
    }
    return CaptureOutcome.Ready(
        parsed.copy(
            screenshotPng = encoded?.first,
            thumbnail = encoded?.second,
        ),
    )
}

private suspend fun evalJs(webView: WebView, script: String): String? =
    suspendCancellableCoroutine { cont ->
        webView.evaluateJavascript(script) { result ->
            if (cont.isActive) cont.resume(result)
        }
    }

/**
 * Converts WebView physical pixel coordinates to CSS layout-viewport pixels using
 * the WebView's visualViewport (falling back to WebView scale) and invokes
 * window.__tetherAnnotate.hit(x, y).
 */
private fun buildHitJs(pxX: Float, pxY: Float, viewW: Int, viewH: Int, scale: Float): String = """
(() => {
  const api = window.__tetherAnnotate;
  if (!api) return null;
  const vv = window.visualViewport;
  const vw = vv && vv.width > 0 ? vv.width : (window.innerWidth || ($viewW / $scale));
  const vh = vv && vv.height > 0 ? vv.height : (window.innerHeight || ($viewH / $scale));
  const ox = vv ? vv.offsetLeft : 0;
  const oy = vv ? vv.offsetTop : 0;
  const sx = $viewW > 0 && vw > 0 ? $viewW / vw : $scale;
  const sy = $viewH > 0 && vh > 0 ? $viewH / vh : $scale;
  const x = ox + ($pxX / sx);
  const y = oy + ($pxY / sy);
  const res = api.hit(x, y);
  if (!res) return null;
  return {
    hit: res,
    url: location.href,
    viewportWidth: Math.round(window.innerWidth || vw),
    viewportHeight: Math.round(window.innerHeight || vh),
    dpr: window.devicePixelRatio || 1,
    scaleX: sx,
    scaleY: sy,
    offsetLeft: ox,
    offsetTop: oy
  };
})()
""".trimIndent()

/**
 * Converts a dragged WebView physical pixel rectangle to CSS layout-viewport
 * pixels and invokes window.__tetherAnnotate.region(rect).
 */
private fun buildRegionJs(
    leftPx: Float,
    topPx: Float,
    widthPx: Float,
    heightPx: Float,
    viewW: Int,
    viewH: Int,
    scale: Float,
): String = """
(() => {
  const api = window.__tetherAnnotate;
  if (!api) return null;
  const vv = window.visualViewport;
  const vw = vv && vv.width > 0 ? vv.width : (window.innerWidth || ($viewW / $scale));
  const vh = vv && vv.height > 0 ? vv.height : (window.innerHeight || ($viewH / $scale));
  const ox = vv ? vv.offsetLeft : 0;
  const oy = vv ? vv.offsetTop : 0;
  const sx = $viewW > 0 && vw > 0 ? $viewW / vw : $scale;
  const sy = $viewH > 0 && vh > 0 ? $viewH / vh : $scale;
  const rect = {
    x: ox + ($leftPx / sx),
    y: oy + ($topPx / sy),
    width: $widthPx / sx,
    height: $heightPx / sy
  };
  const res = api.region(rect);
  if (!res) return null;
  return {
    region: res,
    url: location.href,
    viewportWidth: Math.round(window.innerWidth || vw),
    viewportHeight: Math.round(window.innerHeight || vh),
    dpr: window.devicePixelRatio || 1,
    scaleX: sx,
    scaleY: sy,
    offsetLeft: ox,
    offsetTop: oy
  };
})()
""".trimIndent()

private fun parseJsCapture(
    rawJson: String,
    isRegion: Boolean,
    fallbackUrl: String,
    viewW: Float,
    viewH: Float,
    fallbackScale: Float,
    fallbackDpr: Double,
): PendingPreviewCapture? {
    val root = JSONObject(rawJson)
    val url = root.optString("url").ifEmpty { fallbackUrl }
    val vw = root.optInt("viewportWidth", (viewW / fallbackScale).roundToInt())
    val vh = root.optInt("viewportHeight", (viewH / fallbackScale).roundToInt())
    val dpr = root.optDouble("dpr", fallbackDpr)
    val sx = root.optDouble("scaleX", fallbackScale.toDouble()).toFloat()
    val sy = root.optDouble("scaleY", fallbackScale.toDouble()).toFloat()
    val ox = root.optDouble("offsetLeft", 0.0)
    val oy = root.optDouble("offsetTop", 0.0)

    fun toHighlightPx(r: WebAnnotationRect): Rect {
        val l = ((r.x - ox) * sx).toFloat().coerceIn(0f, viewW)
        val t = ((r.y - oy) * sy).toFloat().coerceIn(0f, viewH)
        val right = ((r.x + r.width - ox) * sx).toFloat().coerceIn(l, viewW)
        val bottom = ((r.y + r.height - oy) * sy).toFloat().coerceIn(t, viewH)
        return Rect(l, t, right, bottom)
    }

    if (!isRegion) {
        val hit = root.optJSONObject("hit") ?: return null
        val rObj = hit.optJSONObject("rect") ?: return null
        val tag = hit.optString("tag")
        if (tag.isEmpty()) return null
        val bounds = WebAnnotationRect(
            x = rObj.optDouble("x"),
            y = rObj.optDouble("y"),
            width = rObj.optDouble("width"),
            height = rObj.optDouble("height"),
        )
        return PendingPreviewCapture(
            url = url,
            viewportWidth = vw,
            viewportHeight = vh,
            dpr = dpr,
            bounds = bounds,
            highlightPx = toHighlightPx(bounds),
            element = WebAnnotationElement(
                tag = tag,
                text = hit.optString("text"),
                selector = hit.optString("selector"),
                component = hit.optString("component"),
                source = hit.optString("source"),
            ),
        )
    }

    val reg = root.optJSONObject("region") ?: return null
    val rObj = reg.optJSONObject("rect") ?: return null
    val bounds = WebAnnotationRect(
        x = rObj.optDouble("x"),
        y = rObj.optDouble("y"),
        width = rObj.optDouble("width"),
        height = rObj.optDouble("height"),
    )
    val itemsArr = reg.optJSONArray("items")
    val items = ArrayList<WebAnnotationElement>()
    if (itemsArr != null) {
        for (i in 0 until itemsArr.length()) {
            val item = itemsArr.optJSONObject(i) ?: continue
            val tag = item.optString("tag")
            if (tag.isEmpty()) continue
            items += WebAnnotationElement(
                tag = tag,
                text = item.optString("text"),
                selector = item.optString("selector"),
                component = item.optString("component"),
                source = item.optString("source"),
            )
        }
    }
    return PendingPreviewCapture(
        url = url,
        viewportWidth = vw,
        viewportHeight = vh,
        dpr = dpr,
        bounds = bounds,
        highlightPx = toHighlightPx(bounds),
        ancestorSelector = reg.optString("ancestorSelector"),
        items = items,
    )
}

/**
 * Draws the visible WebView viewport to a Bitmap, crops around [highlightPx],
 * and scales down so the long edge never exceeds [MAX_SCREENSHOT_SIDE].
 */
private fun captureWebViewBitmap(
    webView: WebView,
    highlightPx: Rect,
    density: Float,
): Bitmap? {
    val vw = webView.width
    val vh = webView.height
    if (vw <= 0 || vh <= 0) return null
    val full = Bitmap.createBitmap(vw, vh, Bitmap.Config.ARGB_8888)
    val canvas = Canvas(full)
    canvas.translate(-webView.scrollX.toFloat(), -webView.scrollY.toFloat())
    webView.draw(canvas)

    val pad = (12f * density).roundToInt()
    val left = (highlightPx.left.roundToInt() - pad).coerceIn(0, vw - 1)
    val top = (highlightPx.top.roundToInt() - pad).coerceIn(0, vh - 1)
    val right = (highlightPx.right.roundToInt() + pad).coerceIn(left + 1, vw)
    val bottom = (highlightPx.bottom.roundToInt() + pad).coerceIn(top + 1, vh)
    val cropW = right - left
    val cropH = bottom - top

    val cropped = Bitmap.createBitmap(full, left, top, cropW, cropH)
    full.recycle()

    val maxSide = maxOf(cropW, cropH)
    if (maxSide <= MAX_SCREENSHOT_SIDE) return cropped
    val ratio = MAX_SCREENSHOT_SIDE.toFloat() / maxSide.toFloat()
    val sw = (cropW * ratio).roundToInt().coerceAtLeast(1)
    val sh = (cropH * ratio).roundToInt().coerceAtLeast(1)
    return Bitmap.createScaledBitmap(cropped, sw, sh, true).also {
        if (it !== cropped) cropped.recycle()
    }
}
