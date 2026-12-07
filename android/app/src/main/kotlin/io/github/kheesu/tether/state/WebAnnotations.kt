package io.github.kheesu.tether.state

import androidx.compose.ui.graphics.ImageBitmap
import io.github.kheesu.tether.net.UploadedAttachment
import kotlin.math.roundToLong
import io.github.kheesu.tether.tr

data class WebAnnotationRect(
    val x: Double,
    val y: Double,
    val width: Double,
    val height: Double,
)

data class WebAnnotationElement(
    val tag: String,
    val text: String = "",
    val selector: String = "",
    val component: String = "",
    val source: String = "",
)

data class WebAnnotation(
    val id: String,
    val url: String,
    val viewportWidth: Int,
    val viewportHeight: Int,
    val dpr: Double,
    val bounds: WebAnnotationRect,
    /** Set for point-click element annotations; null for region drag annotations. */
    val element: WebAnnotationElement? = null,
    val ancestorSelector: String = "",
    val items: List<WebAnnotationElement> = emptyList(),
    val comment: String = "",
    val attachment: UploadedAttachment? = null,
    val includeScreenshot: Boolean = false,
    val thumbnail: ImageBitmap? = null,
)

data class FormattedWebAnnotations(
    val text: String,
    val attachments: List<UploadedAttachment>,
)

private fun formatDpr(dpr: Double): String {
    val scaled = ((if (dpr > 0.0) dpr else 1.0) * 100.0).roundToLong()
    val whole = scaled / 100L
    val frac = scaled % 100L
    return when {
        frac == 0L -> "${whole}x"
        frac % 10L == 0L -> "$whole.${frac / 10L}x"
        else -> "$whole.${frac.toString().padStart(2, '0')}x"
    }
}

private fun meaningfulAncestor(selector: String): String {
    val s = selector.trim()
    val lower = s.lowercase()
    return if (lower == "body" || lower == "html") "" else s
}

/**
 * Formats pending web annotations into the structured prompt block sent to
 * agents, paired with any screenshots that remain enabled. Mirrors
 * web/src/lib/webAnnotations.ts character for character.
 */
fun formatWebAnnotationsForPrompt(
    annotations: List<WebAnnotation>,
    userText: String,
): FormattedWebAnnotations {
    val trimmed = userText.trim()
    if (annotations.isEmpty()) {
        return FormattedWebAnnotations(text = trimmed, attachments = emptyList())
    }

    val attachments = ArrayList<UploadedAttachment>()
    val sections = ArrayList<String>()
    var lastHeader = ""
    val currentEntries = ArrayList<String>()

    fun flushSection() {
        if (lastHeader.isEmpty()) return
        sections += "$lastHeader\n\n${currentEntries.joinToString("\n\n")}"
        currentEntries.clear()
    }

    annotations.forEachIndexed { idx, ann ->
        val header = tr("[Page annotation] {0} ({1}×{2}@{3})", ann.url, ann.viewportWidth, ann.viewportHeight, formatDpr(ann.dpr))
        if (header != lastHeader) {
            flushSection()
            lastHeader = header
        }

        val imgSuffix = if (ann.includeScreenshot && ann.attachment != null) {
            attachments += ann.attachment
            tr(" (see attached image #{0})", attachments.size)
        } else {
            ""
        }

        val lines = ArrayList<String>()
        val el = ann.element
        if (el != null) {
            val textPart = if (el.text.isNotEmpty()) " \"${el.text}\"" else ""
            lines += "#${idx + 1} <${el.tag}>$textPart$imgSuffix"
            if (el.source.isNotEmpty()) {
                val compPart = if (el.component.isNotEmpty()) " (${el.component})" else ""
                lines += tr("- Source: {0}{1}", el.source, compPart)
            } else if (el.component.isNotEmpty()) {
                lines += tr("- Component: {0}", el.component)
            }
            if (el.selector.isNotEmpty()) {
                lines += tr("- Selector: {0}", el.selector)
            }
        } else {
            val w = ann.bounds.width.roundToLong()
            val h = ann.bounds.height.roundToLong()
            lines += tr("#{0} [selected area {1}×{2}]{3}", idx + 1, w, h, imgSuffix)
            val itemSummary = ann.items.joinToString(tr(",")) { item ->
                if (item.text.isNotEmpty()) "${item.tag} \"${item.text}\"" else item.tag
            }
            val ancestor = meaningfulAncestor(ann.ancestorSelector)
            when {
                ancestor.isNotEmpty() && itemSummary.isNotEmpty() -> lines += tr("- Matches: {0} ({1})", ancestor, itemSummary)
                ancestor.isNotEmpty() -> lines += tr("- Matches: {0}", ancestor)
                itemSummary.isNotEmpty() -> lines += tr("- Matches: {0}", itemSummary)
            }
        }

        val comment = ann.comment.trim()
        if (comment.isNotEmpty()) {
            lines += tr("- Comment: {0}", comment)
        }
        currentEntries += lines.joinToString("\n")
    }
    flushSection()

    val body = sections.joinToString("\n\n")
    return FormattedWebAnnotations(
        text = if (trimmed.isNotEmpty()) "$body\n\n$trimmed" else body,
        attachments = attachments,
    )
}
