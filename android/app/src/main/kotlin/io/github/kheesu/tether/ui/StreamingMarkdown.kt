package io.github.kheesu.tether.ui

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Check
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.LocalClipboardManager
import androidx.compose.ui.platform.LocalUriHandler
import androidx.compose.ui.platform.UriHandler
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import com.mikepenz.markdown.m3.Markdown
import com.mikepenz.markdown.m3.markdownColor
import kotlinx.coroutines.delay
import io.github.kheesu.tether.net.Hub
import kotlin.math.ceil
import io.github.kheesu.tether.tr

private const val STREAM_TICK_MS = 32L
private const val STREAM_HORIZON_MS = 150.0

/**
 * Smooth streaming Markdown renderer:
 * - While [streaming] is true, paces newly arrived backlog over a 150ms horizon (32ms ticks)
 *   at grapheme-safe boundaries ([safeCut]).
 * - Splits settled prefix paragraphs from the active tail via [settledLength] and closes
 *   unterminated code fences / emphasis markers on the tail via [closeOpenMarkup].
 * - Renders fenced code blocks with language headers & one-tap copy, and GFM tables with
 *   clean horizontal scroll.
 */
@Composable
fun StreamingMd(
    text: String,
    streaming: Boolean,
    modifier: Modifier = Modifier,
    hub: Hub? = null,
    nodeId: String? = null,
    workspace: String? = null,
) {
    var shown by remember { mutableIntStateOf(if (streaming) 0 else text.length) }

    LaunchedEffect(text, streaming) {
        if (!streaming) {
            shown = text.length
            return@LaunchedEffect
        }
        if (shown > text.length) shown = text.length
        while (shown < text.length) {
            val backlog = text.length - shown
            val step = ceil(backlog / (STREAM_HORIZON_MS / STREAM_TICK_MS)).toInt().coerceAtLeast(2)
            shown = safeCut(text, (shown + step).coerceAtMost(text.length))
            if (shown < text.length) delay(STREAM_TICK_MS)
        }
    }

    val visible = if (!streaming || shown >= text.length) text else text.substring(0, safeCut(text, shown))
    if (visible.isEmpty()) return

    val splitAt = remember(visible, streaming) { if (streaming) settledLength(visible) else visible.length }
    val settled = remember(visible, splitAt) { visible.substring(0, splitAt) }
    val liveTail = remember(visible, splitAt, streaming) {
        if (splitAt < visible.length) {
            val raw = visible.substring(splitAt)
            if (streaming) closeOpenMarkup(raw) else raw
        } else {
            ""
        }
    }

    Column(modifier = modifier, verticalArrangement = Arrangement.spacedBy(8.dp)) {
        if (settled.isNotBlank()) RichMarkdown(settled, hub = hub, nodeId = nodeId, workspace = workspace)
        if (liveTail.isNotBlank()) RichMarkdown(liveTail, hub = hub, nodeId = nodeId, workspace = workspace)
    }
}

/** Avoids cutting inside a UTF-16 surrogate pair. */
internal fun safeCut(text: String, target: Int): Int {
    if (target <= 0) return 0
    if (target >= text.length) return text.length
    return if (Character.isHighSurrogate(text[target - 1]) && Character.isLowSurrogate(text[target])) {
        (target + 1).coerceAtMost(text.length)
    } else {
        target
    }
}

/**
 * Returns the index of the last settled paragraph break (`\n\n`) outside any open fenced
 * code block so settled content stays memoized while only the active trailing block updates.
 */
internal fun settledLength(text: String): Int {
    var fence: Char? = null
    var lastBreak = 0
    var i = 0
    val n = text.length
    while (i < n) {
        val lineEnd = text.indexOf('\n', i).let { if (it == -1) n else it }
        val trimmed = text.substring(i, lineEnd).trim()
        if (trimmed.startsWith("```") || trimmed.startsWith("~~~")) {
            val ch = trimmed[0]
            fence = when {
                fence == null -> ch
                fence == ch -> null
                else -> fence
            }
        } else if (fence == null && trimmed.isEmpty() && lineEnd < n) {
            lastBreak = lineEnd + 1
        }
        i = lineEnd + 1
    }
    return lastBreak
}

/** Closes dangling code fences or bold/code spans on a streaming tail so layout doesn't jump. */
internal fun closeOpenMarkup(tail: String): String {
    var fence: String? = null
    for (line in tail.lines()) {
        val trimmed = line.trim()
        when {
            trimmed.startsWith("```") -> fence = if (fence == null) "```" else if (fence == "```") null else fence
            trimmed.startsWith("~~~") -> fence = if (fence == null) "~~~" else if (fence == "~~~") null else fence
        }
    }
    if (fence != null) return "$tail\n$fence"

    var result = tail
    var ticks = 0
    for (c in result) if (c == '`') ticks++
    if (ticks % 2 == 1) result += "`"
    val boldCount = Regex("""\*\*""").findAll(result).count()
    if (boldCount % 2 == 1) result += "**"
    return result
}

internal sealed interface MdSegment {
    data class Prose(val text: String) : MdSegment
    data class Code(val language: String, val code: String) : MdSegment
    data class Table(val headers: List<String>, val rows: List<List<String>>) : MdSegment
    data class Image(val alt: String, val src: String) : MdSegment
}

private val TABLE_SEP_RE = Regex("""^\|?(\s*:?-{3,}:?\s*\|)+\s*:?-{3,}:?\s*\|?$""")
private val WINDOWS_PATH = Regex("""^[A-Za-z]:[\\/]""")
private val MD_IMAGE_RE = Regex("""!\[([^]]*)]\(([^)\s]+)(?:\s+"[^"]*")?\)""")

/** Splits markdown into prose, fenced code blocks, and GFM tables for native Compose rendering. */
internal fun splitMarkdownSegments(markdown: String): List<MdSegment> {
    val lines = markdown.lines()
    val out = ArrayList<MdSegment>()
    val prose = StringBuilder()

    fun flushProse() {
        val s = prose.toString().trim()
        if (s.isNotEmpty()) out += MdSegment.Prose(s)
        prose.clear()
    }

    var i = 0
    while (i < lines.size) {
        val line = lines[i]
        val trimmed = line.trim()

        // 1. Fenced code block
        if (trimmed.startsWith("```") || trimmed.startsWith("~~~")) {
            val marker = trimmed.substring(0, 3)
            val lang = trimmed.substring(3).trim()
            val codeBuf = StringBuilder()
            var j = i + 1
            var closed = false
            while (j < lines.size) {
                if (lines[j].trim().startsWith(marker)) {
                    closed = true
                    j++
                    break
                }
                if (codeBuf.isNotEmpty()) codeBuf.append('\n')
                codeBuf.append(lines[j])
                j++
            }
            if (closed || codeBuf.isNotEmpty()) {
                flushProse()
                out += MdSegment.Code(lang, codeBuf.toString())
                i = j
                continue
            }
        }

        // 2. GFM pipe table (header row + separator row)
        if (i + 1 < lines.size && trimmed.contains('|') && TABLE_SEP_RE.matches(lines[i + 1].trim())) {
            val headers = parseTableRow(trimmed)
            if (headers.size >= 2) {
                val rows = ArrayList<List<String>>()
                var j = i + 2
                while (j < lines.size) {
                    val rowTrimmed = lines[j].trim()
                    if (rowTrimmed.isEmpty() || !rowTrimmed.contains('|')) break
                    rows += parseTableRow(rowTrimmed)
                    j++
                }
                flushProse()
                out += MdSegment.Table(headers, rows)
                i = j
                continue
            }
        }

        // 3. Markdown image syntax ![alt](url-or-path) — splits inline or standalone images out for native rendering
        val imgMatches = MD_IMAGE_RE.findAll(line).toList()
        if (imgMatches.isNotEmpty()) {
            var cursor = 0
            for (m in imgMatches) {
                val before = line.substring(cursor, m.range.first).trim()
                if (before.isNotEmpty()) {
                    if (prose.isNotEmpty()) prose.append('\n')
                    prose.append(before)
                }
                flushProse()
                out += MdSegment.Image(
                    alt = m.groupValues[1].trim(),
                    src = m.groupValues[2].trim().removePrefix("<").removeSuffix(">"),
                )
                cursor = m.range.last + 1
            }
            val after = line.substring(cursor).trim()
            if (after.isNotEmpty()) {
                if (prose.isNotEmpty()) prose.append('\n')
                prose.append(after)
            }
            i++
            continue
        }

        if (prose.isNotEmpty()) prose.append('\n')
        prose.append(line)
        i++
    }
    flushProse()
    return out
}

private fun parseTableRow(row: String): List<String> {
    val stripped = row.trim().removePrefix("|").removeSuffix("|")
    return stripped.split('|').map { it.trim() }
}

@Composable
private fun RichMarkdown(
    text: String,
    hub: Hub? = null,
    nodeId: String? = null,
    workspace: String? = null,
) {
    val segments = remember(text) { splitMarkdownSegments(text) }
    val cs = MaterialTheme.colorScheme
    val extra = LocalExtra.current
    val baseUriHandler = LocalUriHandler.current
    var previewImageSrc by remember { mutableStateOf<String?>(null) }
    val interceptUriHandler = remember(baseUriHandler, hub, nodeId, workspace) {
        object : UriHandler {
            override fun openUri(uri: String) {
                val trimmed = uri.trim()
                val isLocalFile = trimmed.startsWith("file://", ignoreCase = true) ||
                    trimmed.startsWith("/") ||
                    trimmed.startsWith("~/") ||
                    trimmed.startsWith("./") ||
                    trimmed.startsWith("/nodes/") ||
                    // A Windows node's path: C:/Users/me/a.png, or C:\Users\me\a.png as an agent writes it.
                    WINDOWS_PATH.containsMatchIn(trimmed)
                if (hub != null && isLocalFile && isImagePathOrMime(normalizeLocalImagePath(trimmed))) {
                    previewImageSrc = trimmed
                    return
                }
                runCatching { baseUriHandler.openUri(trimmed) }
            }
        }
    }
    val mdColors = markdownColor(
        text = cs.onBackground,
        codeBackground = cs.surfaceContainer,
        inlineCodeBackground = extra.chip,
        dividerColor = cs.outlineVariant,
    )
    CompositionLocalProvider(LocalUriHandler provides interceptUriHandler) {
        Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
            for (seg in segments) {
                when (seg) {
                    is MdSegment.Prose -> Markdown(seg.text, colors = mdColors, modifier = Modifier.fillMaxWidth())
                    is MdSegment.Code -> CodeBlockCard(language = seg.language, code = seg.code)
                    is MdSegment.Table -> MarkdownTableCard(headers = seg.headers, rows = seg.rows)
                    is MdSegment.Image -> MarkdownImageCard(
                        src = seg.src,
                        alt = seg.alt,
                        hub = hub,
                        nodeId = nodeId,
                        workspace = workspace,
                    )
                }
            }
        }
    }
    previewImageSrc?.let { src ->
        RemoteImagePreviewDialog(
            src = src,
            hub = hub,
            nodeId = nodeId,
            workspace = workspace,
            onDismiss = { previewImageSrc = null },
        )
    }
}

/** Code block with language header bar, horizontal scroll (or wrap for approval commands), and copy action. */
@Composable
fun CodeBlockCard(
    language: String,
    code: String,
    modifier: Modifier = Modifier,
    wrap: Boolean = false,
) {
    @Suppress("DEPRECATION")
    val clipboard = LocalClipboardManager.current
    var copied by remember(code) { mutableStateOf(false) }

    LaunchedEffect(copied) {
        if (copied) {
            delay(1_400)
            copied = false
        }
    }

    val shape = RoundedCornerShape(12.dp)
    Column(
        modifier
            .fillMaxWidth()
            .clip(shape)
            .border(1.dp, MaterialTheme.colorScheme.outlineVariant, shape)
            .background(MaterialTheme.colorScheme.surfaceContainer),
    ) {
        Row(
            Modifier
                .fillMaxWidth()
                .background(MaterialTheme.colorScheme.surfaceContainerHigh)
                .padding(horizontal = 12.dp, vertical = 6.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.SpaceBetween,
        ) {
            Text(
                language.ifBlank { "code" },
                style = MaterialTheme.typography.labelSmall,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
            )
            Row(
                Modifier
                    .clip(RoundedCornerShape(6.dp))
                    .clickable {
                        clipboard.setText(AnnotatedString(code))
                        copied = true
                    }
                    .padding(horizontal = 6.dp, vertical = 2.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(4.dp),
            ) {
                if (copied) {
                    Icon(Icons.Filled.Check, contentDescription = null, modifier = Modifier.size(12.dp), tint = LocalExtra.current.success)
                }
                Text(
                    if (copied) tr("Copied") else tr("Copy"),
                    style = MaterialTheme.typography.labelSmall,
                    color = if (copied) LocalExtra.current.success else MaterialTheme.colorScheme.onSurfaceVariant,
                )
            }
        }
        val codeMod = if (wrap) {
            Modifier.fillMaxWidth().padding(12.dp)
        } else {
            Modifier.fillMaxWidth().horizontalScroll(rememberScrollState()).padding(12.dp)
        }
        Text(
            text = code,
            modifier = codeMod,
            style = Mono,
            color = MaterialTheme.colorScheme.onSurface,
        )
    }
}

/** Horizontally scrollable GFM table with bold header and alternating subtle row shading. */
@Composable
private fun MarkdownTableCard(headers: List<String>, rows: List<List<String>>) {
    val shape = RoundedCornerShape(12.dp)
    val colCount = maxOf(headers.size, rows.maxOfOrNull { it.size } ?: 0)
    if (colCount == 0) return

    Column(
        Modifier
            .fillMaxWidth()
            .clip(shape)
            .border(1.dp, MaterialTheme.colorScheme.outlineVariant, shape)
            .horizontalScroll(rememberScrollState()),
    ) {
        Row(Modifier.background(MaterialTheme.colorScheme.surfaceContainerHigh)) {
            for (c in 0 until colCount) {
                Text(
                    text = headers.getOrElse(c) { "" },
                    modifier = Modifier.widthIn(min = 96.dp, max = 220.dp).padding(horizontal = 10.dp, vertical = 7.dp),
                    style = MaterialTheme.typography.labelMedium,
                    fontWeight = FontWeight.SemiBold,
                    color = MaterialTheme.colorScheme.onSurface,
                )
            }
        }
        for ((rIdx, row) in rows.withIndex()) {
            HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant)
            Row(
                Modifier.background(
                    if (rIdx % 2 == 1) MaterialTheme.colorScheme.surfaceContainer else MaterialTheme.colorScheme.surface,
                ),
            ) {
                for (c in 0 until colCount) {
                    Text(
                        text = row.getOrElse(c) { "" },
                        modifier = Modifier.widthIn(min = 96.dp, max = 220.dp).padding(horizontal = 10.dp, vertical = 7.dp),
                        style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.onSurface,
                    )
                }
            }
        }
    }
}
