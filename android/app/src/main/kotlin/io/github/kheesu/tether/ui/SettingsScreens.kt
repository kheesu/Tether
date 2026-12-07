package io.github.kheesu.tether.ui

import android.content.Intent
import android.net.Uri
import android.provider.Settings
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.ArrowBack
import androidx.compose.material.icons.automirrored.filled.KeyboardArrowRight
import androidx.compose.material.icons.filled.Info
import androidx.compose.material.icons.filled.Lock
import androidx.compose.material.icons.filled.Refresh
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Button
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.Icon
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalUriHandler
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.LifecycleEventObserver
import androidx.lifecycle.compose.LocalLifecycleOwner
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import com.google.protobuf.Timestamp
import tether.hub.v1.NodeState
import io.github.kheesu.tether.auth.Account
import io.github.kheesu.tether.net.EntryRef
import io.github.kheesu.tether.state.AppState
import io.github.kheesu.tether.update.AppUpdater
import io.github.kheesu.tether.update.GITHUB_RELEASES_URL
import io.github.kheesu.tether.update.ReleaseInfo
import io.github.kheesu.tether.update.UpdatePhase
import io.github.kheesu.tether.update.apkAssetName
import java.util.Locale
import io.github.kheesu.tether.L10n
import io.github.kheesu.tether.tr

/** Top-level Settings screen consolidating Devices & Login and About & Update. */
@Composable
fun SettingsScreen(
    account: Account,
    state: AppState,
    updater: AppUpdater,
    nav: Nav,
) {
    val extra = LocalExtra.current
    val currentEntry by account.currentEntry.collectAsStateWithLifecycle()
    val updateState by updater.state.collectAsStateWithLifecycle()
    val badgeVersion = updateState.badgeVersion
    val hubSummary = hubVersionSummary(state, currentEntry)

    Column(
        Modifier
            .fillMaxSize()
            .background(MaterialTheme.colorScheme.background)
            .statusBarsPadding()
            .navigationBarsPadding(),
    ) {
        Row(
            Modifier
                .fillMaxWidth()
                .padding(horizontal = 14.dp, vertical = 10.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            RoundIconBtn(
                icon = Icons.AutoMirrored.Filled.ArrowBack,
                contentDescription = tr("Back"),
                onClick = nav::back,
                size = 40.dp,
            )
            Text(tr("Settings"), style = MaterialTheme.typography.titleMedium, modifier = Modifier.weight(1f))
        }

        Column(
            Modifier
                .weight(1f)
                .fillMaxWidth()
                .padding(horizontal = 16.dp, vertical = 8.dp),
            verticalArrangement = Arrangement.spacedBy(14.dp),
        ) {
            SurfaceGroup {
                SettingsEntryRow(
                    icon = Icons.Filled.Lock,
                    iconBg = extra.chip,
                    iconTint = MaterialTheme.colorScheme.onSurface,
                    title = tr("Devices and sign-in"),
                    note = tr("Entry management, authorized devices and sign-out"),
                    badge = null,
                    onClick = { nav.push(Route.Devices) },
                )
                GroupDivider(66.dp)
                SettingsEntryRow(
                    icon = Icons.Filled.Info,
                    iconBg = if (badgeVersion != null) MaterialTheme.colorScheme.primaryContainer else extra.chip,
                    iconTint = if (badgeVersion != null) MaterialTheme.colorScheme.primary else MaterialTheme.colorScheme.onSurface,
                    title = tr("About and updates"),
                    note = if (badgeVersion != null) {
                        tr("Current {0} · a new version is available", updateState.currentVersion)
                    } else {
                        tr("Current {0} · check for updates and version info", updateState.currentVersion)
                    },
                    badge = badgeVersion,
                    onClick = { nav.push(Route.About) },
                )
                GroupDivider(66.dp)
                val context = LocalContext.current
                SettingsEntryRow(
                    icon = Icons.Filled.Info,
                    iconBg = extra.chip,
                    iconTint = MaterialTheme.colorScheme.onSurface,
                    title = tr("Language"),
                    note = tr("{0} · tap to switch; the app restarts", L10n.languages.first { it.first == L10n.language }.second),
                    badge = null,
                    onClick = {
                        val next = L10n.languages.first { it.first != L10n.language }.first
                        L10n.save(context, next)
                        // The text is chosen at start: start again.
                        context.packageManager.getLaunchIntentForPackage(context.packageName)?.let {
                            context.startActivity(it.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_CLEAR_TASK))
                        }
                        Runtime.getRuntime().exit(0)
                    },
                )
            }

            Spacer(Modifier.weight(1f))

            SurfaceGroup {
                Row(
                    Modifier
                        .fillMaxWidth()
                        .padding(horizontal = 14.dp, vertical = 12.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(12.dp),
                ) {
                    Logo(28.dp)
                    Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                        Text("Tether for Android", style = MaterialTheme.typography.bodySmall, fontWeight = FontWeight.SemiBold)
                        Muted(hubSummary)
                    }
                    Text(
                        updateState.currentVersion,
                        style = Mono,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                }
            }
            Spacer(Modifier.height(4.dp))
        }
    }
}

@Composable
private fun SettingsEntryRow(
    icon: ImageVector,
    iconBg: Color,
    iconTint: Color,
    title: String,
    note: String,
    badge: String?,
    onClick: () -> Unit,
) {
    Row(
        Modifier
            .fillMaxWidth()
            .clickable(onClick = onClick)
            .padding(horizontal = 14.dp, vertical = 14.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(12.dp),
    ) {
        Box(
            Modifier
                .size(36.dp)
                .clip(RoundedCornerShape(10.dp))
                .background(iconBg),
            contentAlignment = Alignment.Center,
        ) {
            Icon(icon, contentDescription = null, modifier = Modifier.size(18.dp), tint = iconTint)
        }
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                Text(
                    title,
                    style = MaterialTheme.typography.bodyMedium,
                    fontWeight = FontWeight.SemiBold,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
                if (badge != null) {
                    StatusPill(
                        text = badge,
                        bg = MaterialTheme.colorScheme.primaryContainer,
                        fg = MaterialTheme.colorScheme.onPrimaryContainer,
                    )
                }
            }
            Text(
                note,
                style = MaterialTheme.typography.bodySmall,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
                maxLines = 2,
                overflow = TextOverflow.Ellipsis,
            )
        }
        Icon(
            Icons.AutoMirrored.Filled.KeyboardArrowRight,
            contentDescription = null,
            modifier = Modifier.size(18.dp),
            tint = MaterialTheme.colorScheme.onSurfaceVariant,
        )
    }
}

/** About & In-App Update screen: version info, GitHub Release check, download/verify, and PackageInstaller flow. */
@Composable
fun AboutUpdateScreen(
    account: Account,
    state: AppState,
    updater: AppUpdater,
    nav: Nav,
) {
    val extra = LocalExtra.current
    val context = LocalContext.current
    val uriHandler = LocalUriHandler.current
    val lifecycleOwner = LocalLifecycleOwner.current
    val currentEntry by account.currentEntry.collectAsStateWithLifecycle()
    val updateState by updater.state.collectAsStateWithLifecycle()
    val phase = updateState.phase
    var showPermissionGuide by remember { mutableStateOf(false) }

    LaunchedEffect(Unit) {
        if (updater.state.value.phase is UpdatePhase.Idle) updater.checkNow()
    }

    DisposableEffect(lifecycleOwner) {
        val observer = LifecycleEventObserver { _, event ->
            if (event == Lifecycle.Event.ON_RESUME) updater.resumeInstallIfPermitted()
        }
        lifecycleOwner.lifecycle.addObserver(observer)
        onDispose { lifecycleOwner.lifecycle.removeObserver(observer) }
    }

    fun openUrl(url: String) = uriHandler.openUri(url)

    fun requestInstall() {
        if (updater.canRequestPackageInstalls()) {
            updater.installReadyApk()
        } else {
            showPermissionGuide = true
        }
    }

    val busy = phase is UpdatePhase.Checking || phase is UpdatePhase.Downloading ||
        phase is UpdatePhase.Verifying || phase is UpdatePhase.Installing

    Column(
        Modifier
            .fillMaxSize()
            .background(MaterialTheme.colorScheme.background)
            .statusBarsPadding()
            .navigationBarsPadding(),
    ) {
        Row(
            Modifier
                .fillMaxWidth()
                .padding(horizontal = 14.dp, vertical = 10.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            RoundIconBtn(
                icon = Icons.AutoMirrored.Filled.ArrowBack,
                contentDescription = tr("Back"),
                onClick = nav::back,
                size = 40.dp,
            )
            Column(Modifier.weight(1f)) {
                Text(tr("About and updates"), style = MaterialTheme.typography.titleMedium)
                Text(
                    tr("Settings → About and updates"),
                    style = MaterialTheme.typography.labelSmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                )
            }
            RoundIconBtn(
                icon = Icons.Filled.Refresh,
                contentDescription = tr("Check for updates"),
                onClick = { updater.checkNow() },
                enabled = !busy,
                size = 38.dp,
                iconSize = 18.dp,
            )
        }

        LazyColumn(
            Modifier.weight(1f),
            contentPadding = PaddingValues(horizontal = 16.dp, vertical = 8.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            // App & Hub version card
            item(key = "app-info") {
                SurfaceGroup {
                    Row(
                        Modifier
                            .fillMaxWidth()
                            .padding(14.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(12.dp),
                    ) {
                        Logo(40.dp)
                        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                            Text("Tether", style = MaterialTheme.typography.titleSmall, fontWeight = FontWeight.Bold)
                            Text(
                                tr("Current version {0} ({1})", updateState.currentVersion, updateState.currentVersionCode),
                                style = MaterialTheme.typography.bodySmall,
                                color = MaterialTheme.colorScheme.onSurfaceVariant,
                            )
                            Text(
                                hubVersionSummary(state, currentEntry),
                                style = MaterialTheme.typography.labelSmall,
                                color = MaterialTheme.colorScheme.onSurfaceVariant,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                            )
                        }
                        when {
                            phase is UpdatePhase.Checking -> CircularProgressIndicator(Modifier.size(18.dp), strokeWidth = 2.dp)
                            updateState.badgeVersion != null -> StatusPill(
                                text = tr("Update available"),
                                bg = extra.warning.copy(alpha = 0.16f),
                                fg = extra.warning,
                            )
                            phase is UpdatePhase.UpToDate -> StatusPill(
                                text = tr("Up to date"),
                                bg = extra.success.copy(alpha = 0.16f),
                                fg = extra.success,
                            )
                        }
                    }
                }
            }

            // Dynamic phase card
            item(key = "update-phase") {
                when (phase) {
                    UpdatePhase.Idle, UpdatePhase.Checking -> CheckingCard()
                    is UpdatePhase.UpToDate -> UpToDateCard(
                        latestVersion = phase.latestVersion,
                        onCheckAgain = { updater.checkNow() },
                        onOpenBrowser = { openUrl(GITHUB_RELEASES_URL) },
                    )
                    is UpdatePhase.Available -> if (phase.skipped) {
                        SkippedReleaseCard(
                            release = phase.release,
                            onDownload = { updater.startDownload(phase.release) },
                            onOpenBrowser = { openUrl(phase.release.htmlUrl) },
                        )
                    } else {
                        AvailableReleaseCard(
                            currentVersion = updateState.currentVersion,
                            release = phase.release,
                            onDownload = { updater.startDownload(phase.release) },
                            onSkip = { updater.skipVersion(phase.release) },
                            onOpenBrowser = { openUrl(phase.release.htmlUrl) },
                        )
                    }
                    is UpdatePhase.Downloading -> DownloadingCard(
                        phase = phase,
                        onCancel = { updater.cancelDownload() },
                    )
                    is UpdatePhase.Verifying -> VerifyingCard(phase.release.version)
                    is UpdatePhase.ReadyToInstall -> ReadyToInstallCard(
                        phase = phase,
                        onDelete = { updater.deleteDownloadedApk() },
                        onInstall = ::requestInstall,
                    )
                    is UpdatePhase.Installing -> InstallingCard(
                        onBackToReady = { updater.resetInstallingToReady() },
                    )
                    is UpdatePhase.CheckFailed -> ErrorCard(
                        badge = tr("Check failed"),
                        title = tr("Couldn't get the latest version info"),
                        detail = phase.message,
                        onRetry = { updater.checkNow() },
                        onOpenBrowser = { openUrl(GITHUB_RELEASES_URL) },
                    )
                    is UpdatePhase.DownloadFailed -> {
                        val progressNote = if (phase.downloadedBytes > 0L) {
                            val totalPart = if (phase.totalBytes > 0L) " / ${formatBytes(phase.totalBytes)}" else ""
                            tr(" (downloaded {0}{1})", formatBytes(phase.downloadedBytes), totalPart)
                        } else {
                            ""
                        }
                        ErrorCard(
                            badge = tr("Download failed"),
                            title = tr("{0} download unfinished", phase.release.version),
                            detail = "${phase.message}$progressNote",
                            onRetry = { updater.startDownload(phase.release) },
                            onOpenBrowser = { openUrl(phase.release.htmlUrl) },
                        )
                    }
                    is UpdatePhase.VerifyFailed -> VerifyFailedCard(
                        phase = phase,
                        onRetry = { updater.startDownload(phase.release) },
                        onOpenBrowser = { openUrl(phase.release.htmlUrl) },
                    )
                    is UpdatePhase.InstallFailed -> ErrorCard(
                        badge = tr("Install failed"),
                        title = phase.title,
                        detail = phase.detail,
                        onRetry = ::requestInstall,
                        onOpenBrowser = { openUrl(phase.release.htmlUrl) },
                    )
                }
            }

            // Update settings section
            item(key = "update-settings-hdr") {
                SectionHeading(tr("Update settings"), Modifier.padding(start = 0.dp))
            }
            item(key = "update-settings") {
                SurfaceGroup {
                    GroupRow(
                        title = tr("Check for updates at launch"),
                        note = tr("Checks at most once a day; fetches only release metadata and never downloads the APK automatically"),
                        trailing = {
                            GroupSwitch(
                                checked = updateState.checkOnStartup,
                                onCheckedChange = updater::setCheckOnStartup,
                            )
                        },
                        onClick = { updater.setCheckOnStartup(!updateState.checkOnStartup) },
                    )
                    GroupDivider()
                    GroupRow(
                        title = tr("Last checked"),
                        note = "${formatLastCheck(updateState.lastCheckMs)} · github.com/kheesu/Tether",
                        chevron = true,
                        onClick = { openUrl(GITHUB_RELEASES_URL) },
                    )
                }
            }
            item { Spacer(Modifier.height(8.dp)) }
        }
    }

    if (showPermissionGuide) {
        val targetVersion = when (phase) {
            is UpdatePhase.ReadyToInstall -> phase.release.version
            is UpdatePhase.InstallFailed -> phase.release.version
            else -> ""
        }
        AlertDialog(
            onDismissRequest = { showPermissionGuide = false },
            title = { Text(tr("\"Install unknown apps\" needs allowing")) },
            text = {
                Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
                    Text(
                        tr("The first in-app update needs install permission for Tether in system settings. After turning it on, press Back to continue installing{0}.", if (targetVersion.isNotEmpty()) " $targetVersion" else ""),
                        style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                    Text(
                        tr("System settings → Install unknown apps → turn on \"Allow from this source\""),
                        style = MaterialTheme.typography.labelMedium,
                        color = MaterialTheme.colorScheme.onSurface,
                        modifier = Modifier
                            .fillMaxWidth()
                            .clip(RoundedCornerShape(10.dp))
                            .background(extra.chip)
                            .padding(horizontal = 12.dp, vertical = 9.dp),
                    )
                }
            },
            dismissButton = {
                TextButton(onClick = { showPermissionGuide = false }) { Text(tr("Not now")) }
            },
            confirmButton = {
                Button(
                    onClick = {
                        showPermissionGuide = false
                        updater.markAwaitingInstallPermission()
                        val intent = Intent(
                            Settings.ACTION_MANAGE_UNKNOWN_APP_SOURCES,
                            Uri.parse("package:${context.packageName}"),
                        )
                        context.startActivity(intent)
                    },
                    shape = CircleShape,
                ) { Text(tr("Open system settings")) }
            },
        )
    }
}

@Composable
private fun CheckingCard() {
    SurfaceGroup {
        Row(
            Modifier
                .fillMaxWidth()
                .padding(16.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            CircularProgressIndicator(Modifier.size(18.dp), strokeWidth = 2.dp)
            Text(tr("Checking GitHub for the latest version…"), style = MaterialTheme.typography.bodyMedium)
        }
    }
}

@Composable
private fun UpToDateCard(
    latestVersion: String,
    onCheckAgain: () -> Unit,
    onOpenBrowser: () -> Unit,
) {
    SurfaceGroup {
        Column(
            Modifier
                .fillMaxWidth()
                .padding(14.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            Text(tr("You're on the latest version"), style = MaterialTheme.typography.bodyMedium, fontWeight = FontWeight.SemiBold)
            Muted(tr("The latest GitHub release is v{0}.", latestVersion))
            Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                OutlinedButton(onClick = onCheckAgain, shape = CircleShape, modifier = Modifier.weight(1f)) {
                    Text(tr("Check again"))
                }
                OutlinedButton(onClick = onOpenBrowser, shape = CircleShape, modifier = Modifier.weight(1f)) {
                    Text(tr("View in browser"))
                }
            }
        }
    }
}

@Composable
private fun SkippedReleaseCard(
    release: ReleaseInfo,
    onDownload: () -> Unit,
    onOpenBrowser: () -> Unit,
) {
    SurfaceGroup {
        Column(
            Modifier
                .fillMaxWidth()
                .padding(14.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            Text(tr("Skipped version {0}", release.version), style = MaterialTheme.typography.bodyMedium, fontWeight = FontWeight.SemiBold)
            Muted(tr("The home screen won't mention this version again; you can still download and install it or view it in a browser any time."))
            Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                Button(onClick = onDownload, shape = CircleShape, modifier = Modifier.weight(1f)) {
                    Text(tr("Download and install"))
                }
                OutlinedButton(onClick = onOpenBrowser, shape = CircleShape, modifier = Modifier.weight(1f)) {
                    Text(tr("View in browser"))
                }
            }
        }
    }
}

@Composable
private fun AvailableReleaseCard(
    currentVersion: String,
    release: ReleaseInfo,
    onDownload: () -> Unit,
    onSkip: () -> Unit,
    onOpenBrowser: () -> Unit,
) {
    val extra = LocalExtra.current
    Column(
        Modifier
            .fillMaxWidth()
            .clip(CardShape)
            .background(extra.raised)
            .border(1.dp, MaterialTheme.colorScheme.primary, CardShape)
            .padding(14.dp),
        verticalArrangement = Arrangement.spacedBy(10.dp),
    ) {
        Row(
            Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.SpaceBetween,
        ) {
            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                StatusPill(
                    text = tr("New version available"),
                    bg = MaterialTheme.colorScheme.primaryContainer,
                    fg = MaterialTheme.colorScheme.onPrimaryContainer,
                )
                Text(
                    "$currentVersion → ${release.version}",
                    style = MaterialTheme.typography.bodyMedium,
                    fontWeight = FontWeight.Bold,
                )
            }
            val size = release.apkAsset?.size ?: 0L
            if (size > 0L) {
                Text(
                    formatBytes(size),
                    style = MaterialTheme.typography.labelSmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                )
            }
        }
        Text(
            "${apkAssetName(release.version)} · SHA256SUMS",
            style = Mono,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
        )
        Column(
            Modifier
                .fillMaxWidth()
                .clip(RoundedCornerShape(12.dp))
                .background(MaterialTheme.colorScheme.background)
                .border(1.dp, extra.rule, RoundedCornerShape(12.dp))
                .padding(12.dp),
            verticalArrangement = Arrangement.spacedBy(6.dp),
        ) {
            Text(tr("Release notes"), style = MaterialTheme.typography.labelLarge, fontWeight = FontWeight.SemiBold)
            if (release.body.isNotBlank()) {
                StreamingMd(text = release.body, streaming = false)
            } else {
                Muted(tr("No release notes"))
            }
        }
        Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
            Button(
                onClick = onDownload,
                shape = CircleShape,
                modifier = Modifier.fillMaxWidth(),
            ) {
                Text(tr("Download and install {0}", release.version))
            }
            Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                OutlinedButton(
                    onClick = onSkip,
                    shape = CircleShape,
                    modifier = Modifier.weight(1f),
                ) {
                    Text(tr("Skip this version"), maxLines = 1, overflow = TextOverflow.Ellipsis)
                }
                OutlinedButton(
                    onClick = onOpenBrowser,
                    shape = CircleShape,
                    modifier = Modifier.weight(1f),
                ) {
                    Text(tr("View in browser"), maxLines = 1, overflow = TextOverflow.Ellipsis)
                }
            }
        }
    }
}

@Composable
private fun DownloadingCard(
    phase: UpdatePhase.Downloading,
    onCancel: () -> Unit,
) {
    val fraction = if (phase.totalBytes > 0L) {
        (phase.downloadedBytes.toFloat() / phase.totalBytes.toFloat()).coerceIn(0f, 1f)
    } else {
        null
    }
    SurfaceGroup {
        Column(
            Modifier
                .fillMaxWidth()
                .padding(14.dp),
            verticalArrangement = Arrangement.spacedBy(9.dp),
        ) {
            Row(
                Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.SpaceBetween,
            ) {
                Text(tr("Downloading {0}…", phase.release.version), style = MaterialTheme.typography.bodyMedium, fontWeight = FontWeight.SemiBold)
                if (fraction != null) {
                    Text(
                        "${(fraction * 100).toInt()}%",
                        style = MaterialTheme.typography.labelLarge,
                        fontWeight = FontWeight.Bold,
                        color = MaterialTheme.colorScheme.primary,
                    )
                }
            }
            if (fraction != null) {
                LinearProgressIndicator(
                    progress = { fraction },
                    modifier = Modifier.fillMaxWidth().height(6.dp),
                    strokeCap = StrokeCap.Round,
                )
            } else {
                LinearProgressIndicator(
                    modifier = Modifier.fillMaxWidth().height(6.dp),
                    strokeCap = StrokeCap.Round,
                )
            }
            Row(
                Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.SpaceBetween,
            ) {
                Text(
                    if (phase.totalBytes > 0L) {
                        "${formatBytes(phase.downloadedBytes)} / ${formatBytes(phase.totalBytes)}"
                    } else {
                        formatBytes(phase.downloadedBytes)
                    },
                    style = Mono,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                )
                val speedEta = formatSpeedAndEta(phase.downloadedBytes, phase.totalBytes, phase.bytesPerSec)
                if (speedEta.isNotEmpty()) {
                    Text(speedEta, style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                }
            }
            Muted(tr("Compares with the release's SHA256SUMS after downloading"))
            OutlinedButton(onClick = onCancel, shape = CircleShape, modifier = Modifier.fillMaxWidth()) {
                Text(tr("Cancel download"))
            }
        }
    }
}

@Composable
private fun VerifyingCard(version: String) {
    SurfaceGroup {
        Row(
            Modifier
                .fillMaxWidth()
                .padding(16.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            CircularProgressIndicator(Modifier.size(18.dp), strokeWidth = 2.dp)
            Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                Text(tr("Verifying SHA-256…"), style = MaterialTheme.typography.bodyMedium, fontWeight = FontWeight.Medium)
                Muted(tr("Comparing with {0}'s SHA256SUMS", version))
            }
        }
    }
}

@Composable
private fun ReadyToInstallCard(
    phase: UpdatePhase.ReadyToInstall,
    onDelete: () -> Unit,
    onInstall: () -> Unit,
) {
    val extra = LocalExtra.current
    SurfaceGroup {
        Column(
            Modifier
                .fillMaxWidth()
                .padding(14.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                StatusPill(
                    text = tr("✓ SHA-256 verified"),
                    bg = extra.success.copy(alpha = 0.16f),
                    fg = extra.success,
                )
                Text(tr("Ready · {0}", phase.release.version), style = MaterialTheme.typography.bodyMedium, fontWeight = FontWeight.SemiBold)
            }
            Column(
                Modifier
                    .fillMaxWidth()
                    .clip(RoundedCornerShape(10.dp))
                    .background(MaterialTheme.colorScheme.surfaceContainerHigh)
                    .padding(horizontal = 10.dp, vertical = 8.dp),
                verticalArrangement = Arrangement.spacedBy(2.dp),
            ) {
                Text(tr("File: {0}", phase.apkFile.name), style = Mono)
                Text(
                    "sha256: ${shortHash(phase.sha256)} ✓",
                    style = Mono,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                )
            }
            Muted(tr("No pop-up will interrupt you; tap \"Install now\" below to open the system installer."))
            Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                OutlinedButton(onClick = onDelete, shape = CircleShape) {
                    Text(tr("Delete installer"))
                }
                Button(onClick = onInstall, shape = CircleShape, modifier = Modifier.weight(1f)) {
                    Text(tr("Install now"))
                }
            }
        }
    }
}

@Composable
private fun InstallingCard(onBackToReady: () -> Unit) {
    SurfaceGroup {
        Column(
            Modifier
                .fillMaxWidth()
                .padding(14.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                CircularProgressIndicator(Modifier.size(18.dp), strokeWidth = 2.dp)
                Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                    Text(tr("Opening the system installer…"), style = MaterialTheme.typography.bodyMedium, fontWeight = FontWeight.SemiBold)
                    Muted(tr("Confirm the update in the system install dialog."))
                }
            }
            OutlinedButton(onClick = onBackToReady, shape = CircleShape, modifier = Modifier.fillMaxWidth()) {
                Text(tr("Back to install preparation"))
            }
        }
    }
}

@Composable
private fun VerifyFailedCard(
    phase: UpdatePhase.VerifyFailed,
    onRetry: () -> Unit,
    onOpenBrowser: () -> Unit,
) {
    val extra = LocalExtra.current
    Column(
        Modifier
            .fillMaxWidth()
            .clip(CardShape)
            .background(extra.raised)
            .border(1.dp, MaterialTheme.colorScheme.error, CardShape)
            .padding(14.dp),
        verticalArrangement = Arrangement.spacedBy(10.dp),
    ) {
        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            StatusPill(
                text = tr("Verification failed"),
                bg = MaterialTheme.colorScheme.error.copy(alpha = 0.16f),
                fg = MaterialTheme.colorScheme.error,
            )
            Text(tr("The installer's integrity doesn't match"), style = MaterialTheme.typography.bodyMedium, fontWeight = FontWeight.SemiBold)
        }
        Muted(phase.message)
        Column(
            Modifier
                .fillMaxWidth()
                .clip(RoundedCornerShape(10.dp))
                .background(MaterialTheme.colorScheme.surfaceContainerHigh)
                .padding(horizontal = 10.dp, vertical = 8.dp),
            verticalArrangement = Arrangement.spacedBy(2.dp),
        ) {
            Text(
                tr("Expected: {0}", phase.expectedSha256?.let(::shortHash) ?: tr("not provided")),
                style = Mono,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
            )
            Text(
                tr("Actual: {0}", shortHash(phase.actualSha256)),
                style = Mono,
                color = MaterialTheme.colorScheme.error,
            )
        }
        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            Button(onClick = onRetry, shape = CircleShape, modifier = Modifier.weight(1f)) {
                Text(tr("Retry"))
            }
            OutlinedButton(onClick = onOpenBrowser, shape = CircleShape, modifier = Modifier.weight(1f)) {
                Text(tr("View in browser"))
            }
        }
    }
}

@Composable
private fun ErrorCard(
    badge: String,
    title: String,
    detail: String,
    onRetry: () -> Unit,
    onOpenBrowser: () -> Unit,
) {
    val extra = LocalExtra.current
    Column(
        Modifier
            .fillMaxWidth()
            .clip(CardShape)
            .background(extra.raised)
            .border(1.dp, MaterialTheme.colorScheme.error, CardShape)
            .padding(14.dp),
        verticalArrangement = Arrangement.spacedBy(10.dp),
    ) {
        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            StatusPill(
                text = badge,
                bg = MaterialTheme.colorScheme.error.copy(alpha = 0.16f),
                fg = MaterialTheme.colorScheme.error,
            )
            Text(
                title,
                style = MaterialTheme.typography.bodyMedium,
                fontWeight = FontWeight.SemiBold,
                maxLines = 2,
                overflow = TextOverflow.Ellipsis,
            )
        }
        Text(
            detail,
            style = Mono,
            color = MaterialTheme.colorScheme.error,
            modifier = Modifier
                .fillMaxWidth()
                .clip(RoundedCornerShape(10.dp))
                .background(MaterialTheme.colorScheme.error.copy(alpha = 0.10f))
                .padding(horizontal = 10.dp, vertical = 8.dp),
        )
        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            Button(onClick = onRetry, shape = CircleShape, modifier = Modifier.weight(1f)) {
                Text(tr("Retry"))
            }
            OutlinedButton(onClick = onOpenBrowser, shape = CircleShape, modifier = Modifier.weight(1f)) {
                Text(tr("View in browser"))
            }
        }
    }
}

@Composable
private fun StatusPill(text: String, bg: Color, fg: Color) {
    Text(
        text = text,
        style = MaterialTheme.typography.labelSmall,
        fontWeight = FontWeight.SemiBold,
        color = fg,
        modifier = Modifier
            .clip(CircleShape)
            .background(bg)
            .padding(horizontal = 8.dp, vertical = 2.dp),
    )
}

/**
 * Summarizes the connected Hub entry and, when an online entry-host node is
 * present, its version (the proto carries no dedicated hub version field).
 */
private fun hubVersionSummary(state: AppState, entry: EntryRef?): String {
    val hostVersion = state.nodes.values
        .firstOrNull { it.node.entryHost && it.node.state == NodeState.NODE_STATE_ONLINE }
        ?.node?.info?.version?.takeIf { it.isNotBlank() }
    val entryLabel = entry?.let { it.title.ifBlank { it.origin } }
    return when {
        hostVersion != null && entryLabel != null -> tr("Connected to hub {0} · {1}", hostVersion, entryLabel)
        hostVersion != null -> tr("Connected to hub {0}", hostVersion)
        entryLabel != null -> tr("Connected to hub · {0}", entryLabel)
        else -> tr("Connected to the Hub")
    }
}

private fun shortHash(hex: String): String =
    if (hex.length <= 16) hex else "${hex.take(8)}…${hex.takeLast(8)}"

private fun formatSpeedAndEta(downloaded: Long, total: Long, bytesPerSec: Long): String {
    if (bytesPerSec <= 0L) return ""
    val speed = "${formatBytes(bytesPerSec)}/s"
    if (total <= 0L || downloaded >= total) return speed
    val remainingSec = ((total - downloaded) / bytesPerSec).coerceAtLeast(1L)
    val eta = if (remainingSec < 60L) {
        tr("{0} s left", remainingSec)
    } else {
        String.format(Locale.US, tr("%d min %d s left"), remainingSec / 60L, remainingSec % 60L)
    }
    return "$speed · $eta"
}

private fun formatLastCheck(lastCheckMs: Long): String {
    if (lastCheckMs <= 0L) return tr("Not checked yet")
    return ago(Timestamp.newBuilder().setSeconds(lastCheckMs / 1000L).build())
}
