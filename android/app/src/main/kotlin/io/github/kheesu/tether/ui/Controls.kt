package io.github.kheesu.tether.ui

import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.animateColorAsState
import androidx.compose.animation.animateContentSize
import androidx.compose.animation.core.Animatable
import androidx.compose.animation.core.CubicBezierEasing
import androidx.compose.animation.core.Spring
import androidx.compose.animation.core.animateDpAsState
import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.animation.core.spring
import androidx.compose.animation.core.tween
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.slideInVertically
import androidx.compose.animation.slideOutVertically
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.gestures.Orientation
import androidx.compose.foundation.gestures.draggable
import androidx.compose.foundation.gestures.rememberDraggableState
import androidx.compose.foundation.interaction.InteractionSource
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.interaction.collectIsPressedAsState
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ColumnScope
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.offset
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.KeyboardArrowRight
import androidx.compose.material.icons.filled.Check
import androidx.compose.material.icons.filled.Close
import androidx.compose.material3.Icon
import androidx.compose.material3.LocalContentColor
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Switch
import androidx.compose.material3.SwitchDefaults
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.composed
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.shadow
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Shape
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.hapticfeedback.HapticFeedbackType
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.LocalHapticFeedback
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.role
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.IntOffset
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.launch
import kotlin.math.roundToInt
import io.github.kheesu.tether.tr

val CardShape = RoundedCornerShape(18.dp)
val ControlShape = RoundedCornerShape(12.dp)
val LargeShape = RoundedCornerShape(26.dp)
val PillShape = CircleShape

val EaseSnap = CubicBezierEasing(0.22f, 1f, 0.36f, 1f)
val EaseOut = CubicBezierEasing(0.16f, 1f, 0.3f, 1f)

@Composable
fun plainInteraction(): MutableInteractionSource = remember { MutableInteractionSource() }

/**
 * Tactile press-squish & spring rebound adapted from ccd-android's `pressFeel`.
 */
fun Modifier.pressFeel(
    source: InteractionSource,
    haptic: HapticFeedbackType? = HapticFeedbackType.TextHandleMove,
    downScale: Float = 0.96f,
): Modifier = composed {
    val pressed by source.collectIsPressedAsState()
    val haptics = LocalHapticFeedback.current
    LaunchedEffect(pressed) {
        if (pressed && haptic != null) haptics.performHapticFeedback(haptic)
    }
    val scale by animateFloatAsState(
        targetValue = if (pressed) downScale else 1f,
        animationSpec = if (pressed) tween(60) else spring(dampingRatio = 0.58f, stiffness = Spring.StiffnessMedium),
        label = "pressScale",
    )
    graphicsLayer {
        scaleX = scale
        scaleY = scale
    }
}

/** Raised floating surface with subtle shadow in light theme and crisp hairline ring in both themes. */
@Composable
fun Modifier.raisedSurface(
    shape: Shape = CardShape,
    lift: Dp = 8.dp,
    color: Color = LocalExtra.current.raised,
): Modifier {
    val extra = LocalExtra.current
    return this
        .then(
            if (lift > 0.dp && !extra.isDark) {
                Modifier.shadow(
                    elevation = lift,
                    shape = shape,
                    ambientColor = Color.Black.copy(alpha = 0.08f),
                    spotColor = Color.Black.copy(alpha = 0.14f),
                )
            } else {
                Modifier
            },
        )
        .clip(shape)
        .background(color)
        .border(1.dp, extra.ring, shape)
}

/** Grouped card container matching ccd-android's `Group`. */
@Composable
fun SurfaceGroup(
    modifier: Modifier = Modifier,
    color: Color = LocalExtra.current.raised,
    content: @Composable ColumnScope.() -> Unit,
) {
    CompositionLocalProvider(LocalContentColor provides contrastForeground(color)) {
        Column(
            modifier
                .fillMaxWidth()
                .raisedSurface(CardShape, lift = 3.dp, color = color),
            content = content,
        )
    }
}

/** Hairline divider inside a [SurfaceGroup]. */
@Composable
fun GroupDivider(inset: Dp = 16.dp) {
    Box(
        Modifier
            .fillMaxWidth()
            .padding(start = inset)
            .height(1.dp)
            .background(LocalExtra.current.rule),
    )
}

/** Muted section heading above a [SurfaceGroup]. */
@Composable
fun SectionHeading(text: String, modifier: Modifier = Modifier) {
    Text(
        text = text,
        modifier = modifier.padding(start = 16.dp, top = 16.dp, bottom = 6.dp),
        style = MaterialTheme.typography.labelLarge,
        color = MaterialTheme.colorScheme.onSurfaceVariant,
    )
}

/** Tactile settings / session-menu row inside [SurfaceGroup]. */
@Composable
fun GroupRow(
    title: String,
    note: String? = null,
    value: String? = null,
    titleColor: Color = MaterialTheme.colorScheme.onSurface,
    chevron: Boolean = false,
    enabled: Boolean = true,
    leading: (@Composable () -> Unit)? = null,
    trailing: (@Composable () -> Unit)? = null,
    onClick: (() -> Unit)? = null,
) {
    val src = remember { MutableInteractionSource() }
    Row(
        Modifier
            .fillMaxWidth()
            .then(
                if (onClick != null) {
                    Modifier.clickable(
                        interactionSource = src,
                        indication = null,
                        enabled = enabled,
                        onClick = onClick,
                    )
                } else {
                    Modifier
                },
            )
            .heightIn(min = 50.dp)
            .padding(horizontal = 16.dp, vertical = 11.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(12.dp),
    ) {
        if (leading != null) {
            Box(Modifier.size(22.dp), contentAlignment = Alignment.Center) {
                leading()
            }
        }
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
            Text(
                text = title,
                style = MaterialTheme.typography.bodyMedium,
                fontWeight = FontWeight.Medium,
                color = if (enabled) titleColor else MaterialTheme.colorScheme.onSurfaceVariant.copy(alpha = 0.55f),
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
            )
            if (!note.isNullOrBlank()) {
                Text(
                    text = note,
                    style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                    maxLines = 2,
                    overflow = TextOverflow.Ellipsis,
                )
            }
        }
        if (!value.isNullOrBlank()) {
            Text(
                text = value,
                style = MaterialTheme.typography.bodySmall,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
            )
        }
        if (trailing != null) {
            trailing()
        } else if (chevron) {
            Icon(
                Icons.AutoMirrored.Filled.KeyboardArrowRight,
                contentDescription = null,
                modifier = Modifier.size(18.dp),
                tint = MaterialTheme.colorScheme.onSurfaceVariant,
            )
        }
    }
}

/** Checkmark indicator for selected rows in pickers. */
@Composable
fun TickMark(selected: Boolean, tint: Color = MaterialTheme.colorScheme.primary) {
    Box(Modifier.size(22.dp), contentAlignment = Alignment.Center) {
        if (selected) {
            Icon(Icons.Filled.Check, contentDescription = tr("Selected"), modifier = Modifier.size(18.dp), tint = tint)
        }
    }
}

/** Compact themed Switch for boolean options inside [GroupRow]. */
@Composable
fun GroupSwitch(checked: Boolean, onCheckedChange: (Boolean) -> Unit, accent: Color = MaterialTheme.colorScheme.primary) {
    Switch(
        checked = checked,
        onCheckedChange = onCheckedChange,
        colors = SwitchDefaults.colors(
            checkedThumbColor = Color.White,
            checkedTrackColor = accent,
        ),
    )
}

/**
 * Circular tactile floating icon button (used in floating pill header, sheet close, etc.).
 */
@Composable
fun RoundIconBtn(
    icon: ImageVector,
    contentDescription: String,
    onClick: () -> Unit,
    modifier: Modifier = Modifier,
    size: Dp = 40.dp,
    iconSize: Dp = 19.dp,
    flat: Boolean = false,
    enabled: Boolean = true,
    tint: Color = MaterialTheme.colorScheme.onSurface,
    containerColor: Color = if (flat) Color.Transparent else LocalExtra.current.raised,
) {
    val src = remember { MutableInteractionSource() }
    val extra = LocalExtra.current
    Box(
        modifier
            .size(size)
            .pressFeel(src, if (enabled) HapticFeedbackType.TextHandleMove else null, 0.92f)
            .then(
                if (flat) Modifier.clip(CircleShape)
                else Modifier
                    .clip(CircleShape)
                    .background(containerColor)
                    .border(1.dp, extra.ring, CircleShape),
            )
            .semantics {
                this.contentDescription = contentDescription
                role = Role.Button
            }
            .clickable(interactionSource = src, indication = null, enabled = enabled, onClick = onClick),
        contentAlignment = Alignment.Center,
    ) {
        Icon(
            imageVector = icon,
            contentDescription = null,
            modifier = Modifier.size(iconSize),
            tint = if (enabled) tint else MaterialTheme.colorScheme.onSurfaceVariant.copy(alpha = 0.45f),
        )
    }
}

/**
 * Sliding segmented pill control adapted from ccd-android's `Segments`.
 */
@Composable
fun <T> SegmentedPill(
    options: List<Pair<T, String>>,
    selected: T,
    onSelect: (T) -> Unit,
    modifier: Modifier = Modifier,
    height: Dp = 36.dp,
) {
    if (options.isEmpty()) return
    val extra = LocalExtra.current
    val idx = options.indexOfFirst { it.first == selected }.coerceAtLeast(0)
    BoxWithConstraints(
        modifier
            .height(height)
            .clip(CircleShape)
            .background(extra.chip)
            .border(1.dp, extra.rule, CircleShape)
            .padding(3.dp),
    ) {
        val segWidth = maxWidth / options.size
        val thumbOffset by animateDpAsState(
            targetValue = segWidth * idx,
            animationSpec = tween(220, easing = EaseSnap),
            label = "segThumb",
        )
        Box(
            Modifier
                .offset(x = thumbOffset)
                .width(segWidth)
                .height(height - 6.dp)
                .raisedSurface(CircleShape, lift = 2.dp),
        )
        Row(Modifier.fillMaxSize()) {
            for ((value, label) in options) {
                val active = value == selected
                val fg by animateColorAsState(
                    targetValue = if (active) MaterialTheme.colorScheme.onSurface else MaterialTheme.colorScheme.onSurfaceVariant,
                    animationSpec = tween(160),
                    label = "segFg",
                )
                Box(
                    Modifier
                        .weight(1f)
                        .height(height - 6.dp)
                        .clip(CircleShape)
                        .clickable(plainInteraction(), null) { onSelect(value) },
                    contentAlignment = Alignment.Center,
                ) {
                    Text(
                        text = label,
                        style = MaterialTheme.typography.labelMedium,
                        fontWeight = if (active) FontWeight.SemiBold else FontWeight.Medium,
                        color = fg,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
            }
        }
    }
}

/** Compact pill chip used in composer toolbar & quick filter bar. */
@Composable
fun PillChip(
    label: String,
    onClick: () -> Unit,
    modifier: Modifier = Modifier,
    leading: (@Composable () -> Unit)? = null,
    textColor: Color = MaterialTheme.colorScheme.onSurface,
    containerColor: Color = LocalExtra.current.chip,
    borderColor: Color = LocalExtra.current.rule,
) {
    val src = remember { MutableInteractionSource() }
    Row(
        modifier
            .pressFeel(src, HapticFeedbackType.TextHandleMove, 0.95f)
            .clip(CircleShape)
            .background(containerColor)
            .border(1.dp, borderColor, CircleShape)
            .clickable(interactionSource = src, indication = null, onClick = onClick)
            .padding(horizontal = 11.dp, vertical = 6.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(5.dp),
    ) {
        if (leading != null) leading()
        Text(
            text = label,
            style = MaterialTheme.typography.labelMedium,
            color = textColor,
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
        )
    }
}

/**
 * Floating inset rounded bottom sheet matching ccd-android's `Sheet`:
 * dimmed backdrop, large 26.dp corners inset from edges, grabber handle, circular close button,
 * centered title/subtitle, drag-to-dismiss, and smooth scrolling content.
 */
@Composable
fun FloatingSheet(
    visible: Boolean,
    onDismiss: () -> Unit,
    title: String,
    subtitle: String? = null,
    leading: (@Composable () -> Unit)? = null,
    content: @Composable ColumnScope.() -> Unit,
) {
    val extra = LocalExtra.current
    val scope = rememberCoroutineScope()
    val pull = remember { Animatable(0f) }
    LaunchedEffect(visible) { if (visible) pull.snapTo(0f) }
    val limit = with(LocalDensity.current) { 90.dp.toPx() }

    AnimatedVisibility(visible = visible, enter = fadeIn(tween(200)), exit = fadeOut(tween(180))) {
        Box(
            Modifier
                .fillMaxSize()
                .background(Color.Black.copy(alpha = if (extra.isDark) 0.56f else 0.34f))
                .clickable(plainInteraction(), null, onClick = onDismiss),
        )
    }

    BoxWithConstraints(Modifier.fillMaxSize(), contentAlignment = Alignment.BottomCenter) {
        val maxSheetHeight = maxHeight * 0.85f
        AnimatedVisibility(
            visible = visible,
            enter = slideInVertically(tween(280, easing = EaseSnap)) { it },
            exit = slideOutVertically(tween(210, easing = EaseOut)) { it },
        ) {
            Column(
                Modifier
                    .navigationBarsPadding()
                    .padding(horizontal = 10.dp, vertical = 10.dp)
                    .fillMaxWidth()
                    .offset { IntOffset(0, pull.value.roundToInt()) }
                    .clip(LargeShape)
                    .background(extra.sheet)
                    .border(1.dp, extra.ring, LargeShape)
                    .clickable(plainInteraction(), null) {}
                    .heightIn(max = maxSheetHeight)
                    .animateContentSize(tween(180)),
            ) {
                Column(
                    Modifier
                        .fillMaxWidth()
                        .draggable(
                            state = rememberDraggableState { delta ->
                                scope.launch { pull.snapTo((pull.value + delta).coerceAtLeast(0f)) }
                            },
                            orientation = Orientation.Vertical,
                            onDragStopped = { velocity ->
                                if (pull.value > limit || velocity > 1400f) {
                                    onDismiss()
                                } else {
                                    scope.launch { pull.animateTo(0f, tween(200, easing = EaseOut)) }
                                }
                            },
                        ),
                ) {
                    Box(
                        Modifier
                            .fillMaxWidth()
                            .padding(top = 8.dp, bottom = 4.dp),
                        contentAlignment = Alignment.Center,
                    ) {
                        Box(
                            Modifier
                                .size(width = 36.dp, height = 4.5.dp)
                                .clip(CircleShape)
                                .background(MaterialTheme.colorScheme.onSurface.copy(alpha = 0.22f)),
                        )
                    }
                    Row(
                        Modifier
                            .fillMaxWidth()
                            .padding(horizontal = 12.dp)
                            .padding(bottom = 8.dp),
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        RoundIconBtn(
                            icon = Icons.Filled.Close,
                            contentDescription = tr("Close"),
                            onClick = onDismiss,
                            size = 38.dp,
                            iconSize = 18.dp,
                        )
                        Column(
                            Modifier
                                .weight(1f)
                                .padding(horizontal = 8.dp),
                            horizontalAlignment = Alignment.CenterHorizontally,
                        ) {
                            Row(
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(6.dp),
                            ) {
                                if (leading != null) leading()
                                Text(
                                    text = title,
                                    style = MaterialTheme.typography.titleMedium,
                                    color = MaterialTheme.colorScheme.onSurface,
                                    textAlign = TextAlign.Center,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                )
                            }
                            if (!subtitle.isNullOrBlank()) {
                                Text(
                                    text = subtitle,
                                    style = MaterialTheme.typography.bodySmall,
                                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                )
                            }
                        }
                        Spacer(Modifier.size(38.dp))
                    }
                }
                Column(
                    Modifier
                        .fillMaxWidth()
                        .weight(1f, fill = false)
                        .verticalScroll(rememberScrollState())
                        .padding(horizontal = 14.dp)
                        .padding(bottom = 16.dp),
                ) {
                    CompositionLocalProvider(LocalContentColor provides MaterialTheme.colorScheme.onSurface) {
                        content()
                    }
                }
            }
        }
    }
}
