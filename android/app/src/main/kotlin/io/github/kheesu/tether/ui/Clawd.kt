package io.github.kheesu.tether.ui

import android.content.res.AssetManager
import android.graphics.Bitmap
import android.graphics.BitmapFactory
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.layout.size
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.runtime.withFrameNanos
import androidx.compose.ui.Modifier
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.delay
import kotlin.math.roundToInt

/** What clawd.json says about one sheet of frames (written by ccd-android's prepare_clawd.py). */
data class SpriteInfo(
    val file: String = "",
    val w: Int = 0,
    val h: Int = 0,
    val cols: Int = 16,
    val frames: Int = 0,
    val fps: Float = 12f,
    val ax: Int = 0,
    val loopFrom: Int = 0,
    val loopTo: Int = 0,
    val left: Int = 0,
    val right: Int = 0,
    val px: Int = 10,
) {
    /** The frame to show [ms] after the animation began. With [rest] > 0 the repeating part ends, the last frame is held for that long, and it starts over. */
    fun frameAt(ms: Float, rest: Int = 0): Int {
        val per = 1000f / fps
        val whole = (loopTo + 1) * per
        if (ms < whole) return (ms / per).toInt().coerceIn(0, loopTo)
        val loop = (loopTo - loopFrom + 1) * per
        val t = (ms - whole) % (loop + rest)
        return if (t < rest) loopTo else loopFrom + ((t - rest) / per).toInt().coerceIn(0, loopTo - loopFrom)
    }

    /** How long after [ms] the picture next changes (so nothing has to wake up in between). */
    fun untilChange(ms: Float, rest: Int = 0): Float {
        val per = 1000f / fps
        val whole = (loopTo + 1) * per
        if (ms < whole) return per - ms % per
        val t = (ms - whole) % ((loopTo - loopFrom + 1) * per + rest)
        return if (t < rest) rest - t else per - (t - rest) % per
    }
}

/**
 * Merges opaque pixels of a [w] x [h] frame into maximal single-colour rectangles
 * (left, top, right, bottom in sheet pixels, and ARGB colour).
 *
 * Drawing Clawd from these blocks keeps every pixel razor-sharp at arbitrary DPI
 * without GPU bitmap smoothing or neighbour-frame bleeding.
 */
fun blocksOf(pixels: IntArray, w: Int, h: Int): IntArray {
    val out = ArrayList<Int>()
    var open = HashMap<Long, Int>() // (left, right, colour) of a run in the row above -> index in out
    for (y in 0 until h) {
        val next = HashMap<Long, Int>()
        var x = 0
        while (x < w) {
            val c = pixels[y * w + x]
            if ((c ushr 24) < 128) {
                x++
                continue
            }
            var e = x + 1
            while (e < w && pixels[y * w + e] == c) e++
            val key = (x.toLong() shl 48) or (e.toLong() shl 32) or (c.toLong() and 0xFFFFFFFFL)
            val at = open[key]
            if (at != null) {
                out[at + 3] = y + 1
                next[key] = at
            } else {
                next[key] = out.size
                out.add(x)
                out.add(y)
                out.add(e)
                out.add(y + 1)
                out.add(c)
            }
            x = e
        }
        open = next
    }
    return out.toIntArray()
}

/** One animation as a sheet of frames: a way in (played once) and a part that repeats. */
class Sprite(val image: ImageBitmap, val info: SpriteInfo) {
    private val cache = HashMap<Int, IntArray>()

    fun frameAt(ms: Float, rest: Int = 0): Int = info.frameAt(ms, rest)

    fun untilChange(ms: Float, rest: Int = 0): Float = info.untilChange(ms, rest)

    /** Frame [f] as merged rectangles, read from the sheet once and cached. */
    fun blocks(f: Int): IntArray = cache.getOrPut(f) {
        val w = info.w
        val h = info.h
        val px = IntArray(w * h)
        image.readPixels(px, f % info.cols * w, f / info.cols * h, w, h)
        blocksOf(px, w, h)
    }
}

/**
 * How big Clawd is drawn, as the side of one pixel of the art. Three sizes and no others,
 * matching ccd-android: a mark among icons, a figure in a line of text, and the hero on empty pages.
 */
object ClawdSize {
    val Mark = 2.dp
    val Inline = 4.dp
    val Hero = 6.dp
}

/** How long nothing has to be typed or said before Clawd nods off above the composer. */
const val CLAWD_NAP_AFTER_MS = 20_000L

/** How long his warm-up lasts: the stretch, played through once (72 frames at 12 fps). */
const val CLAWD_WARM_UP_MS = 5_900L

/**
 * Chooses Clawd's pose above the composer, mirroring ccd-android's `clawdPose`.
 */
fun clawdPose(
    online: Boolean,
    working: Boolean,
    waiting: Boolean,
    warming: Boolean,
    idleMs: Long,
): String = when {
    !online -> "snooze"
    waiting -> "walk"
    working -> "laptop"
    warming -> "stretch"
    idleMs >= CLAWD_NAP_AFTER_MS -> "snooze"
    else -> "stand"
}

/** Bundled Clawd sprites, loaded once from `assets/clawd/` by [io.github.kheesu.tether.TetherApp]. */
val LocalClawd = staticCompositionLocalOf<Map<String, Sprite>> { error("LocalClawd not provided") }

/**
 * Renders Clawd in one of the official animations bundled in `assets/clawd/`:
 * `"walk"`, `"laptop"`, `"snooze"`, `"stretch"`, and `"front"`.
 */
@Composable
fun Clawd(
    pose: String,
    unit: Dp,
    modifier: Modifier = Modifier,
    playing: Boolean = true,
    rest: Int = 0,
    flush: Boolean = false,
    held: Boolean = false,
) {
    val sprite = LocalClawd.current.getValue(pose)
    val i = sprite.info
    val idle = if (held) i.loopFrom else 0
    var frame by remember(sprite) { mutableIntStateOf(if (playing) 0 else idle) }
    LaunchedEffect(sprite, playing, rest, idle) {
        if (!playing) {
            frame = idle
            return@LaunchedEffect
        }
        val start = withFrameNanos { it }
        while (true) {
            val ms = (withFrameNanos { it } - start) / 1_000_000f
            frame = sprite.frameAt(ms, rest)
            // Asleep until the picture changes: 12 times a second, never once per display refresh.
            delay(sprite.untilChange(ms, rest).toLong() + 1)
        }
    }
    val density = LocalDensity.current
    // Screen pixels per pixel of the art: an even number so half-pixel game art ("front") lands on whole pixels too.
    val n = (with(density) { unit.toPx() } / 2f).roundToInt().coerceAtLeast(1) * 2
    val w = (i.w * n + i.px / 2) / i.px
    val h = (i.h * n + i.px / 2) / i.px
    val cut = if (flush) i.left * n / i.px else 0
    val blocks = sprite.blocks(frame)
    Canvas(modifier.size(with(density) { (w - cut).toDp() }, with(density) { h.toDp() }).clearAndSetSemantics { }) {
        fun at(v: Int) = ((v * n * 2 + i.px) / (2 * i.px)).toFloat()
        var k = 0
        while (k < blocks.size) {
            val l = at(blocks[k]) - cut
            val t = at(blocks[k + 1])
            val r = at(blocks[k + 2]) - cut
            val b = at(blocks[k + 3])
            if (r > l && b > t) drawRect(Color(blocks[k + 4]), Offset(l, t), Size(r - l, b - t))
            k += 5
        }
    }
}

/** Loads the bundled Clawd manifest and WebP sprite sheets synchronously from `assets/clawd/`. */
fun loadClawdAssets(assets: AssetManager): Map<String, Sprite> {
    val manifest = assets.open("clawd/clawd.json").bufferedReader().use { it.readText() }
    val infos = parseClawdManifest(manifest)
    val opts = BitmapFactory.Options().apply {
        inScaled = false
        inPreferredConfig = Bitmap.Config.ARGB_8888
    }
    return infos.mapValues { (_, info) ->
        val bytes = assets.open("clawd/${info.file}").use { it.readBytes() }
        val bmp = BitmapFactory.decodeByteArray(bytes, 0, bytes.size, opts)
            ?: error("failed to decode clawd/${info.file}")
        Sprite(bmp.asImageBitmap(), info)
    }
}

/**
 * Parses `clawd.json` (`{ pose: { file, w, h, cols, frames, fps, ax, left, right, loopFrom, loopTo, px, ... } }`)
 * in pure Kotlin without Android `org.json` stubs so JVM unit tests exercise it directly.
 */
fun parseClawdManifest(json: String): Map<String, SpriteInfo> {
    var i = 0
    fun skipWs() {
        while (i < json.length && json[i].isWhitespace()) i++
    }
    fun expect(ch: Char) {
        skipWs()
        require(i < json.length && json[i] == ch) { "expected '$ch' at $i" }
        i++
    }
    fun readString(): String {
        expect('"')
        val sb = StringBuilder()
        while (i < json.length) {
            val c = json[i++]
            if (c == '"') return sb.toString()
            if (c != '\\') {
                sb.append(c)
                continue
            }
            require(i < json.length) { "unterminated escape at $i" }
            when (val esc = json[i++]) {
                '"', '\\', '/' -> sb.append(esc)
                'b' -> sb.append('\b')
                'f' -> sb.append('\u000C')
                'n' -> sb.append('\n')
                'r' -> sb.append('\r')
                't' -> sb.append('\t')
                'u' -> {
                    require(i + 4 <= json.length) { "invalid unicode escape at $i" }
                    sb.append(json.substring(i, i + 4).toInt(16).toChar())
                    i += 4
                }
                else -> sb.append(esc)
            }
        }
        error("unterminated string")
    }
    fun readValue(): String {
        skipWs()
        if (i < json.length && json[i] == '"') return readString()
        val start = i
        while (i < json.length && json[i] != ',' && json[i] != '}' && !json[i].isWhitespace()) i++
        return json.substring(start, i)
    }
    fun readFlatObject(): Map<String, String> {
        val map = LinkedHashMap<String, String>()
        expect('{')
        skipWs()
        if (i < json.length && json[i] == '}') {
            i++
            return map
        }
        while (true) {
            val key = readString()
            expect(':')
            map[key] = readValue()
            skipWs()
            when {
                i < json.length && json[i] == ',' -> i++
                i < json.length && json[i] == '}' -> {
                    i++
                    return map
                }
                else -> error("expected ',' or '}' at $i")
            }
        }
    }

    val out = LinkedHashMap<String, SpriteInfo>()
    expect('{')
    skipWs()
    if (i < json.length && json[i] == '}') return out
    while (true) {
        val pose = readString()
        expect(':')
        val f = readFlatObject()
        out[pose] = SpriteInfo(
            file = f["file"] ?: "",
            w = f["w"]?.toInt() ?: 0,
            h = f["h"]?.toInt() ?: 0,
            cols = f["cols"]?.toInt() ?: 16,
            frames = f["frames"]?.toInt() ?: 0,
            fps = f["fps"]?.toFloat() ?: 12f,
            ax = f["ax"]?.toInt() ?: 0,
            loopFrom = f["loopFrom"]?.toInt() ?: 0,
            loopTo = f["loopTo"]?.toInt() ?: 0,
            left = f["left"]?.toInt() ?: 0,
            right = f["right"]?.toInt() ?: 0,
            px = f["px"]?.toInt() ?: 10,
        )
        skipWs()
        when {
            i < json.length && json[i] == ',' -> i++
            i < json.length && json[i] == '}' -> return out
            else -> error("expected ',' or '}' at $i")
        }
    }
}
