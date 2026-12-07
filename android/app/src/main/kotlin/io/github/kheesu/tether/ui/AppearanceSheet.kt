package io.github.kheesu.tether.ui

import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.gestures.detectHorizontalDragGestures
import androidx.compose.foundation.gestures.detectTapGestures
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Check
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableFloatStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import io.github.kheesu.tether.tr

private val ACCENT_SWATCHES = listOf(
    tr("Cobalt") to "#2563EB",
    tr("Terracotta") to "#D97757",
    tr("Emerald") to "#10B981",
    tr("Violet") to "#8B5CF6",
    tr("Azure") to "#0EA5E9",
    tr("Rose") to "#E11D48",
    tr("Amber") to "#D97706",
    tr("White") to "#FFFFFF",
)

private val BACKGROUND_SWATCHES = listOf(
    tr("OLED black") to "#000000",
    tr("Starlight black") to "#111215",
    tr("Deep sea blue") to "#0B1220",
    tr("Dark forest") to "#0D1612",
    tr("Warm charcoal") to "#1C1B19",
    tr("White") to "#FFFFFF",
    tr("Warm paper white") to "#FAF9F5",
    tr("Ice white") to "#F3F8FF",
)

/**
 * T3code-inspired floating Appearance & System Color Studio sheet for Android:
 * - Light / Dark / Follow System segmented selector
 * - Curated surface presets (Codex, Pure Black OLED, Claude, Ocean, Grove, Iris)
 * - Free System Accent color swatches + draggable rainbow hue bar + hex input
 * - Free Background color swatches + draggable hue/brightness bars + hex input
 * - Automatic pure-white foreground on dark/black backgrounds with live mini preview!
 */
@Composable
fun AppearanceSheet(
    visible: Boolean,
    onDismiss: () -> Unit,
) {
    val config = LocalAppearanceConfig.current
    val store = LocalAppearanceStore.current ?: return
    val extra = LocalExtra.current
    val cs = MaterialTheme.colorScheme

    FloatingSheet(
        visible = visible,
        onDismiss = onDismiss,
        title = tr("Appearance and system colors"),
        subtitle = if (extra.isDark) tr("Dark background · high-contrast white text applied") else tr("Light background · picking black or a dark color flips text to white"),
    ) {
        // 1. Live contrast preview card
        Box(
            Modifier
                .fillMaxWidth()
                .clip(CardShape)
                .background(cs.background)
                .border(1.dp, extra.ring, CardShape)
                .padding(14.dp),
        ) {
            Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                Row(
                    Modifier.fillMaxWidth(),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.SpaceBetween,
                ) {
                    Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                        ClaudeSparkIcon(15.dp)
                        Text(tr("Live preview"), style = MaterialTheme.typography.labelLarge, color = cs.onBackground)
                    }
                    Text(
                        if (extra.isDark) tr("White text · high contrast") else tr("Dark ink text · high contrast"),
                        style = MaterialTheme.typography.labelSmall,
                        color = cs.onSurfaceVariant,
                    )
                }
                Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.End) {
                    Text(
                        tr("Crisp white text on deep black"),
                        style = MaterialTheme.typography.bodySmall,
                        color = extra.bubbleText,
                        modifier = Modifier
                            .clip(RoundedCornerShape(14.dp))
                            .background(extra.bubble)
                            .padding(horizontal = 12.dp, vertical = 7.dp),
                    )
                }
                Row(
                    Modifier.fillMaxWidth(),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.SpaceBetween,
                ) {
                    Text(tr("Body text and code blocks stay sharp"), style = MaterialTheme.typography.bodySmall, color = cs.onBackground)
                    Box(
                        Modifier
                            .clip(CircleShape)
                            .background(cs.primary)
                            .padding(horizontal = 12.dp, vertical = 4.dp),
                    ) {
                        Text(tr("Send"), style = MaterialTheme.typography.labelSmall, color = cs.onPrimary, fontWeight = FontWeight.SemiBold)
                    }
                }
            }
        }

        // 2. Theme mode
        SectionHeading(tr("Color scheme"), Modifier.padding(start = 2.dp))
        SegmentedPill(
            options = ThemeMode.entries.map { it to it.label },
            selected = config.mode,
            onSelect = { store.setMode(it) },
            modifier = Modifier.fillMaxWidth(),
            height = 38.dp,
        )

        // 3. Curated presets (including Pure Black OLED)
        SectionHeading(tr("Theme preset"), Modifier.padding(start = 2.dp))
        FlowRow(
            Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.spacedBy(8.dp),
            verticalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            for (preset in SurfacePreset.entries) {
                val active = config.preset == preset && config.customBackgroundHex == null && config.customAccentHex == null
                Row(
                    Modifier
                        .clip(RoundedCornerShape(14.dp))
                        .background(if (active) cs.primaryContainer else extra.raised)
                        .border(if (active) 1.5.dp else 1.dp, if (active) cs.primary else extra.ring, RoundedCornerShape(14.dp))
                        .clickable { store.setPreset(preset) }
                        .padding(horizontal = 11.dp, vertical = 8.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(7.dp),
                ) {
                    Row(
                        Modifier
                            .size(width = 24.dp, height = 16.dp)
                            .clip(CircleShape)
                            .border(1.dp, extra.ring, CircleShape),
                    ) {
                        Box(Modifier.weight(1f).height(16.dp).background(preset.darkBg))
                        Box(Modifier.weight(1f).height(16.dp).background(preset.darkAccent))
                    }
                    Text(
                        preset.label,
                        style = MaterialTheme.typography.labelMedium,
                        color = if (active) cs.onPrimaryContainer else cs.onSurface,
                        fontWeight = if (active) FontWeight.SemiBold else FontWeight.Medium,
                    )
                }
            }
        }

        // 4. Free System Accent Color
        SectionHeading(tr("Accent color (free pick)"), Modifier.padding(start = 2.dp))
        SurfaceGroup {
            Column(Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                SwatchRow(
                    swatches = ACCENT_SWATCHES,
                    selectedHex = config.customAccentHex,
                    onPick = { store.setCustomAccent(it) },
                )
                val currentAccent = parseHexColor(config.customAccentHex) ?: cs.primary
                val (initHue, _, _) = remember(currentAccent) { colorToHsv(currentAccent) }
                var hue by remember(config.customAccentHex) { mutableFloatStateOf(initHue) }
                HueSpectrumSlider(
                    hue = hue,
                    onHueChange = { nextHue ->
                        hue = nextHue
                        store.setCustomAccent(colorToHex(hsvToColor(nextHue, 0.78f, if (extra.isDark) 0.96f else 0.86f)))
                    },
                )
                HexColorField(
                    label = tr("Accent HEX"),
                    hex = config.customAccentHex,
                    fallback = colorToHex(cs.primary),
                    onValidHex = { store.setCustomAccent(it) },
                    onClear = if (config.customAccentHex != null) ({ store.setCustomAccent(null) }) else null,
                )
            }
        }

        // 5. Free Custom Background Color
        SectionHeading(tr("Background (black switches to white text)"), Modifier.padding(start = 2.dp))
        SurfaceGroup {
            Column(Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                SwatchRow(
                    swatches = BACKGROUND_SWATCHES,
                    selectedHex = config.customBackgroundHex,
                    onPick = { store.setCustomBackground(it) },
                )
                val currentBg = parseHexColor(config.customBackgroundHex) ?: cs.background
                val (bgH, bgS, bgV) = remember(currentBg) { colorToHsv(currentBg) }
                var hue by remember(config.customBackgroundHex) { mutableFloatStateOf(bgH) }
                var brightness by remember(config.customBackgroundHex) { mutableFloatStateOf(bgV) }
                var sat by remember(config.customBackgroundHex) { mutableFloatStateOf(bgS.coerceIn(0f, 0.55f)) }

                Muted(tr("Background lightness (left: black #000000 ↔ right: white #FFFFFF)"))
                BrightnessSlider(
                    hue = hue,
                    saturation = sat,
                    value = brightness,
                    onValueChange = { nextV ->
                        brightness = nextV
                        val effectiveSat = if (nextV <= 0.03f || nextV >= 0.98f) 0f else sat
                        store.setCustomBackground(colorToHex(hsvToColor(hue, effectiveSat, nextV)))
                    },
                )
                Muted(tr("Background hue (tint toward black-blue / black-green / warm white)"))
                HueSpectrumSlider(
                    hue = hue,
                    onHueChange = { nextH ->
                        hue = nextH
                        sat = if (brightness < 0.5f) 0.42f else 0.08f
                        val clampedV = brightness.coerceIn(0.08f, 0.96f)
                        brightness = clampedV
                        store.setCustomBackground(colorToHex(hsvToColor(nextH, sat, clampedV)))
                    },
                )
                HexColorField(
                    label = tr("Background HEX"),
                    hex = config.customBackgroundHex,
                    fallback = colorToHex(cs.background),
                    onValidHex = { store.setCustomBackground(it) },
                    onClear = if (config.customBackgroundHex != null) ({ store.setCustomBackground(null) }) else null,
                )
            }
        }

        if (config != AppearanceConfig()) {
            Spacer(Modifier.height(12.dp))
            OutlinedButton(
                onClick = { store.reset() },
                shape = CircleShape,
                modifier = Modifier.fillMaxWidth(),
            ) {
                Text(tr("Restore all default colors"))
            }
        }
    }
}

@Composable
private fun SwatchRow(
    swatches: List<Pair<String, String>>,
    selectedHex: String?,
    onPick: (String) -> Unit,
) {
    val extra = LocalExtra.current
    FlowRow(
        horizontalArrangement = Arrangement.spacedBy(10.dp),
        verticalArrangement = Arrangement.spacedBy(10.dp),
    ) {
        for ((label, hex) in swatches) {
            val color = parseHexColor(hex) ?: Color.Black
            val active = selectedHex.equals(hex, ignoreCase = true)
            Box(
                Modifier
                    .size(32.dp)
                    .clip(CircleShape)
                    .background(color)
                    .border(
                        width = if (active) 2.5.dp else 1.dp,
                        color = if (active) MaterialTheme.colorScheme.primary else extra.ring,
                        shape = CircleShape,
                    )
                    .clickable { onPick(hex) }
                    .semantics { contentDescription = "$label $hex" },
                contentAlignment = Alignment.Center,
            ) {
                if (active) {
                    Icon(
                        Icons.Filled.Check,
                        contentDescription = null,
                        modifier = Modifier.size(16.dp),
                        tint = contrastForeground(color),
                    )
                }
            }
        }
    }
}

@Composable
private fun HueSpectrumSlider(hue: Float, onHueChange: (Float) -> Unit) {
    val rainbow = remember {
        listOf(
            Color(0xFFFF3B30),
            Color(0xFFFFCC00),
            Color(0xFF34C759),
            Color(0xFF00C7BE),
            Color(0xFF2563EB),
            Color(0xFFAF52DE),
            Color(0xFFFF2D55),
            Color(0xFFFF3B30),
        )
    }
    Box(
        Modifier
            .fillMaxWidth()
            .height(28.dp)
            .pointerInput(Unit) {
                detectTapGestures { offset ->
                    val frac = (offset.x / size.width).coerceIn(0f, 1f)
                    onHueChange(frac * 360f)
                }
            }
            .pointerInput(Unit) {
                detectHorizontalDragGestures { change, _ ->
                    change.consume()
                    val frac = (change.position.x / size.width).coerceIn(0f, 1f)
                    onHueChange(frac * 360f)
                }
            },
        contentAlignment = Alignment.Center,
    ) {
        Canvas(Modifier.fillMaxWidth().height(16.dp)) {
            drawRoundRect(
                brush = Brush.horizontalGradient(rainbow),
                cornerRadius = CornerRadius(size.height / 2f, size.height / 2f),
            )
            val cx = (hue / 360f).coerceIn(0f, 1f) * size.width
            drawCircle(Color.White, radius = 9.dp.toPx(), center = Offset(cx, size.height / 2f))
            drawCircle(hsvToColor(hue, 0.85f, 0.9f), radius = 6.dp.toPx(), center = Offset(cx, size.height / 2f))
            drawCircle(Color.Black.copy(alpha = 0.25f), radius = 9.dp.toPx(), center = Offset(cx, size.height / 2f), style = Stroke(1.5f))
        }
    }
}

@Composable
private fun BrightnessSlider(
    hue: Float,
    saturation: Float,
    value: Float,
    onValueChange: (Float) -> Unit,
) {
    val startColor = Color.Black
    val midColor = hsvToColor(hue, saturation.coerceAtLeast(0.15f), 0.5f)
    val endColor = Color.White
    Box(
        Modifier
            .fillMaxWidth()
            .height(28.dp)
            .pointerInput(Unit) {
                detectTapGestures { offset ->
                    val frac = (offset.x / size.width).coerceIn(0f, 1f)
                    onValueChange(frac)
                }
            }
            .pointerInput(Unit) {
                detectHorizontalDragGestures { change, _ ->
                    change.consume()
                    val frac = (change.position.x / size.width).coerceIn(0f, 1f)
                    onValueChange(frac)
                }
            },
        contentAlignment = Alignment.Center,
    ) {
        Canvas(Modifier.fillMaxWidth().height(16.dp)) {
            drawRoundRect(
                brush = Brush.horizontalGradient(listOf(startColor, midColor, endColor)),
                cornerRadius = CornerRadius(size.height / 2f, size.height / 2f),
            )
            val cx = value.coerceIn(0f, 1f) * size.width
            val picked = hsvToColor(hue, if (value <= 0.03f || value >= 0.98f) 0f else saturation, value)
            drawCircle(Color.White, radius = 9.dp.toPx(), center = Offset(cx, size.height / 2f))
            drawCircle(picked, radius = 6.dp.toPx(), center = Offset(cx, size.height / 2f))
            drawCircle(Color.Black.copy(alpha = 0.35f), radius = 9.dp.toPx(), center = Offset(cx, size.height / 2f), style = Stroke(1.5f))
        }
    }
}

@Composable
private fun HexColorField(
    label: String,
    hex: String?,
    fallback: String,
    onValidHex: (String) -> Unit,
    onClear: (() -> Unit)?,
) {
    var draft by remember(hex) { mutableStateOf(hex ?: "") }
    val extra = LocalExtra.current
    val cs = MaterialTheme.colorScheme
    Row(
        Modifier.fillMaxWidth(),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(10.dp),
    ) {
        Text(label, style = MaterialTheme.typography.labelMedium, color = cs.onSurfaceVariant)
        Row(
            Modifier
                .weight(1f)
                .height(36.dp)
                .clip(ControlShape)
                .background(extra.chip)
                .border(1.dp, extra.rule, ControlShape)
                .padding(horizontal = 10.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            val preview = parseHexColor(draft) ?: parseHexColor(fallback) ?: cs.primary
            Box(Modifier.size(14.dp).clip(CircleShape).background(preview).border(1.dp, extra.ring, CircleShape))
            BasicTextField(
                value = draft,
                onValueChange = { raw ->
                    draft = raw
                    normalizeHexColor(raw)?.let(onValidHex)
                },
                singleLine = true,
                textStyle = Mono.copy(color = cs.onSurface),
                cursorBrush = SolidColor(cs.primary),
                modifier = Modifier.weight(1f),
                decorationBox = { inner ->
                    Box(contentAlignment = Alignment.CenterStart) {
                        if (draft.isEmpty()) Text(fallback, style = Mono, color = cs.onSurfaceVariant.copy(alpha = 0.65f))
                        inner()
                    }
                },
            )
        }
        if (onClear != null) {
            PillChip(label = tr("Default"), onClick = onClear)
        }
    }
}
