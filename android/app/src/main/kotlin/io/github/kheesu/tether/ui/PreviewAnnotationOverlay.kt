package io.github.kheesu.tether.ui

import androidx.compose.foundation.Canvas
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.gestures.awaitEachGesture
import androidx.compose.foundation.gestures.awaitFirstDown
import androidx.compose.foundation.gestures.drag
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Close
import androidx.compose.material.icons.outlined.HideImage
import androidx.compose.material3.Button
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.material3.rememberModalBottomSheetState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Rect
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.PathEffect
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.hapticfeedback.HapticFeedbackType
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.LocalHapticFeedback
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.launch
import kotlin.math.abs
import kotlin.math.roundToInt
import io.github.kheesu.tether.tr

/**
 * Transparent gesture & highlight layer placed above the preview WebView when
 * annotation mode is active: single tap selects an element, long-press drag
 * selects a rectangular region.
 */
@Composable
internal fun PreviewAnnotationOverlay(
    highlightPx: Rect?,
    capturing: Boolean,
    onClearPending: () -> Unit,
    onTap: (Offset) -> Unit,
    onRegion: (left: Float, top: Float, width: Float, height: Float) -> Unit,
) {
    val haptic = LocalHapticFeedback.current
    val primaryColor = MaterialTheme.colorScheme.primary
    var dragOrigin by remember { mutableStateOf<Offset?>(null) }
    var dragEnd by remember { mutableStateOf<Offset?>(null) }

    Box(
        Modifier
            .fillMaxSize()
            .pointerInput(Unit) {
                awaitEachGesture {
                    val down = awaitFirstDown(requireUnconsumed = false)
                    val downPos = down.position
                    var movedPastSlop = false
                    var lifted = false
                    val slop = viewConfiguration.touchSlop
                    val timedOut = withTimeoutOrNull(viewConfiguration.longPressTimeoutMillis) {
                        while (true) {
                            val event = awaitPointerEvent()
                            val change = event.changes.firstOrNull { it.id == down.id }
                                ?: return@withTimeoutOrNull Unit
                            if (!change.pressed) {
                                change.consume()
                                lifted = true
                                return@withTimeoutOrNull Unit
                            }
                            if ((change.position - downPos).getDistance() > slop) {
                                movedPastSlop = true
                                return@withTimeoutOrNull Unit
                            }
                        }
                    } == null

                    if (timedOut && !lifted && !movedPastSlop) {
                        haptic.performHapticFeedback(HapticFeedbackType.LongPress)
                        onClearPending()
                        dragOrigin = downPos
                        dragEnd = downPos
                        var lastPos = downPos
                        val completed = drag(down.id) { change ->
                            change.consume()
                            lastPos = change.position
                            dragEnd = lastPos
                        }
                        dragOrigin = null
                        dragEnd = null
                        if (completed) {
                            val left = minOf(downPos.x, lastPos.x).coerceIn(0f, size.width.toFloat())
                            val top = minOf(downPos.y, lastPos.y).coerceIn(0f, size.height.toFloat())
                            val right = maxOf(downPos.x, lastPos.x).coerceIn(0f, size.width.toFloat())
                            val bottom = maxOf(downPos.y, lastPos.y).coerceIn(0f, size.height.toFloat())
                            val w = right - left
                            val h = bottom - top
                            if (w >= 6f && h >= 6f) {
                                onRegion(left, top, w, h)
                            } else {
                                onTap(lastPos)
                            }
                        }
                    } else if (lifted && !movedPastSlop) {
                        onTap(downPos)
                    }
                }
            },
    ) {
        Canvas(Modifier.fillMaxSize()) {
            val start = dragOrigin
            val end = dragEnd
            if (start != null && end != null) {
                val left = minOf(start.x, end.x)
                val top = minOf(start.y, end.y)
                val rectSize = Size(abs(end.x - start.x), abs(end.y - start.y))
                drawRect(
                    color = primaryColor.copy(alpha = 0.16f),
                    topLeft = Offset(left, top),
                    size = rectSize,
                )
                drawRect(
                    color = primaryColor,
                    topLeft = Offset(left, top),
                    size = rectSize,
                    style = Stroke(
                        width = 2.dp.toPx(),
                        pathEffect = PathEffect.dashPathEffect(floatArrayOf(12f, 8f), 0f),
                    ),
                )
            }
            highlightPx?.let { r ->
                drawRect(
                    color = primaryColor.copy(alpha = 0.16f),
                    topLeft = Offset(r.left, r.top),
                    size = Size(r.width, r.height),
                )
                drawRect(
                    color = primaryColor,
                    topLeft = Offset(r.left, r.top),
                    size = Size(r.width, r.height),
                    style = Stroke(width = 2.dp.toPx()),
                )
            }
        }

        if (capturing) {
            Row(
                Modifier
                    .align(Alignment.TopCenter)
                    .padding(top = 10.dp)
                    .raisedSurface(CircleShape, lift = 6.dp)
                    .padding(horizontal = 12.dp, vertical = 6.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                CircularProgressIndicator(Modifier.size(14.dp), strokeWidth = 1.6.dp)
                Text(tr("Capturing the annotation…"), style = MaterialTheme.typography.labelMedium)
            }
        }
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
internal fun AnnotationCommentSheet(
    capture: PendingPreviewCapture,
    onDismiss: () -> Unit,
    onSubmit: suspend (comment: String, includeScreenshot: Boolean) -> Unit,
) {
    val sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true)
    val scope = rememberCoroutineScope()
    var comment by remember(capture) { mutableStateOf("") }
    var includeShot by remember(capture) { mutableStateOf(capture.screenshotPng != null) }
    var submitting by remember(capture) { mutableStateOf(false) }

    val title = capture.element?.let { el ->
        "<${el.tag}>${if (el.text.isNotEmpty()) " \"${el.text}\"" else ""}"
    } ?: tr("Selected area {0}×{1}", capture.bounds.width.roundToInt(), capture.bounds.height.roundToInt())

    val detail = capture.element?.let { el ->
        el.source.ifEmpty { el.selector }
    } ?: if (capture.ancestorSelector.isNotEmpty() &&
        !capture.ancestorSelector.equals("body", ignoreCase = true) &&
        !capture.ancestorSelector.equals("html", ignoreCase = true)
    ) {
        capture.ancestorSelector
    } else {
        tr("{0} matching elements", capture.items.size)
    }

    ModalBottomSheet(onDismissRequest = onDismiss, sheetState = sheetState) {
        Column(
            Modifier
                .fillMaxWidth()
                .navigationBarsPadding()
                .imePadding()
                .padding(horizontal = 18.dp, vertical = 6.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            Row(
                Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.Top,
                horizontalArrangement = Arrangement.spacedBy(10.dp),
            ) {
                if (includeShot && capture.thumbnail != null) {
                    Box(
                        Modifier
                            .size(56.dp)
                            .clip(ControlShape)
                            .border(1.dp, LocalExtra.current.rule, ControlShape),
                    ) {
                        Image(
                            bitmap = capture.thumbnail,
                            contentDescription = tr("Annotation screenshot preview"),
                            contentScale = ContentScale.Crop,
                            modifier = Modifier.fillMaxSize(),
                        )
                        Box(
                            Modifier
                                .align(Alignment.TopEnd)
                                .padding(2.dp)
                                .size(18.dp)
                                .clip(CircleShape)
                                .background(MaterialTheme.colorScheme.surface.copy(alpha = 0.9f))
                                .clickable { includeShot = false },
                            contentAlignment = Alignment.Center,
                        ) {
                            Icon(
                                Icons.Outlined.HideImage,
                                contentDescription = tr("No screenshot"),
                                modifier = Modifier.size(11.dp),
                                tint = MaterialTheme.colorScheme.onSurfaceVariant,
                            )
                        }
                    }
                }
                Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                    Text(
                        title,
                        style = MaterialTheme.typography.titleSmall,
                        maxLines = 2,
                        overflow = TextOverflow.Ellipsis,
                    )
                    if (detail.isNotBlank()) {
                        Text(
                            detail,
                            style = Mono,
                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                            maxLines = 2,
                            overflow = TextOverflow.Ellipsis,
                        )
                    }
                }
                IconButton(onClick = onDismiss, modifier = Modifier.size(28.dp)) {
                    Icon(Icons.Filled.Close, contentDescription = tr("Cancel"), modifier = Modifier.size(16.dp))
                }
            }

            OutlinedTextField(
                value = comment,
                onValueChange = { comment = it },
                placeholder = { Text(tr("Write what to change…")) },
                minLines = 2,
                maxLines = 4,
                shape = ControlShape,
                modifier = Modifier.fillMaxWidth(),
            )

            Row(
                Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(10.dp, Alignment.End),
            ) {
                OutlinedButton(
                    onClick = onDismiss,
                    enabled = !submitting,
                    shape = CircleShape,
                ) { Text(tr("Cancel")) }
                Button(
                    onClick = {
                        submitting = true
                        scope.launch {
                            try {
                                onSubmit(comment, includeShot)
                            } finally {
                                submitting = false
                            }
                        }
                    },
                    enabled = !submitting,
                    shape = CircleShape,
                ) {
                    if (submitting) {
                        CircularProgressIndicator(Modifier.size(14.dp), strokeWidth = 1.6.dp)
                        Spacer(Modifier.width(6.dp))
                    }
                    Text(tr("Add annotation"))
                }
            }
            Spacer(Modifier.height(6.dp))
        }
    }
}
