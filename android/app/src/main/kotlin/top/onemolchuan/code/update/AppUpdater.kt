package top.onemolchuan.code.update

import android.app.PendingIntent
import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.content.pm.PackageInstaller
import android.content.pm.PackageManager
import android.os.Build
import androidx.fragment.app.FragmentActivity
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.isActive
import kotlinx.coroutines.job
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import okhttp3.OkHttpClient
import okhttp3.Request
import org.json.JSONObject
import top.onemolchuan.code.TrizanoApp
import java.io.File
import java.io.IOException
import java.security.MessageDigest
import java.util.concurrent.TimeUnit
import top.onemolchuan.code.tr

const val GITHUB_LATEST_RELEASE_API = "https://api.github.com/repos/1molchuan/Trizano/releases/latest"
const val GITHUB_RELEASES_URL = "https://github.com/1molchuan/Trizano/releases"
const val SHA256SUMS_NAME = "SHA256SUMS"

fun apkAssetName(version: String): String = "trizano_${version}_android.apk"

/** SemVer 2.0.0 version supporting an optional leading `v`/`V` prefix and pre-release identifiers. */
data class SemVer(
    val major: Int,
    val minor: Int,
    val patch: Int,
    val preRelease: List<String> = emptyList(),
) : Comparable<SemVer> {
    override fun compareTo(other: SemVer): Int {
        compareValuesBy(this, other, SemVer::major, SemVer::minor, SemVer::patch).let { if (it != 0) return it }
        if (preRelease.isEmpty() && other.preRelease.isEmpty()) return 0
        if (preRelease.isEmpty()) return 1
        if (other.preRelease.isEmpty()) return -1
        for (i in 0 until minOf(preRelease.size, other.preRelease.size)) {
            val a = preRelease[i]
            val b = other.preRelease[i]
            if (a == b) continue
            val an = a.toLongOrNull()
            val bn = b.toLongOrNull()
            return when {
                an != null && bn != null -> an.compareTo(bn)
                an != null -> -1
                bn != null -> 1
                else -> a.compareTo(b)
            }
        }
        return preRelease.size.compareTo(other.preRelease.size)
    }

    companion object {
        private val PATTERN = Regex("""^[vV]?(\d+)\.(\d+)\.(\d+)(?:-([0-9A-Za-z.-]+))?(?:\+[0-9A-Za-z.-]+)?$""")

        fun parse(raw: String): SemVer? {
            val m = PATTERN.matchEntire(raw.trim()) ?: return null
            val pre = m.groupValues[4].takeIf { it.isNotEmpty() }?.split('.') ?: emptyList()
            if (pre.any { it.isEmpty() }) return null
            return SemVer(
                major = m.groupValues[1].toIntOrNull() ?: return null,
                minor = m.groupValues[2].toIntOrNull() ?: return null,
                patch = m.groupValues[3].toIntOrNull() ?: return null,
                preRelease = pre,
            )
        }
    }
}

/** Reports whether [candidate] is semantically newer than [current]. */
fun isNewerVersion(current: String, candidate: String): Boolean {
    val cur = SemVer.parse(current) ?: return false
    val next = SemVer.parse(candidate) ?: return false
    return next > cur
}

private val SHA256_LINE = Regex("""^([0-9a-fA-F]{64})\s+\*?(\S.*)$""")

/** Parses `sha256sum` output (`<hex>  <filename>`) into a filename-to-lowercase-hex map. */
fun parseSha256Sums(content: String): Map<String, String> = buildMap {
    for (rawLine in content.lineSequence()) {
        val line = rawLine.trim()
        if (line.isEmpty() || line.startsWith("#")) continue
        val m = SHA256_LINE.matchEntire(line) ?: continue
        put(m.groupValues[2].trim().removePrefix("./"), m.groupValues[1].lowercase())
    }
}

data class ReleaseAsset(
    val name: String,
    val downloadUrl: String,
    val size: Long,
)

data class ReleaseInfo(
    val version: String,
    val tagName: String,
    val body: String,
    val htmlUrl: String,
    val apkAsset: ReleaseAsset?,
    val sha256Asset: ReleaseAsset?,
)

/** Parses the GitHub Latest Release JSON payload at the network boundary. */
internal fun parseReleaseJson(json: String): ReleaseInfo {
    val obj = JSONObject(json)
    val tag = obj.optString("tag_name").trim()
    if (tag.isEmpty()) throw IOException(tr("The GitHub release response has no tag_name"))
    val version = tag.removePrefix("v").removePrefix("V")
    val body = if (obj.isNull("body")) "" else obj.optString("body")
    val htmlUrl = obj.optString("html_url").trim().ifEmpty { GITHUB_RELEASES_URL }
    val apkName = apkAssetName(version)
    var apkAsset: ReleaseAsset? = null
    var sha256Asset: ReleaseAsset? = null
    val assets = obj.optJSONArray("assets")
    if (assets != null) {
        for (i in 0 until assets.length()) {
            val a = assets.getJSONObject(i)
            val name = a.optString("name")
            val url = a.optString("browser_download_url")
            val size = a.optLong("size", 0L)
            if (url.isEmpty()) continue
            when (name) {
                apkName -> apkAsset = ReleaseAsset(name, url, size)
                SHA256SUMS_NAME -> sha256Asset = ReleaseAsset(name, url, size)
            }
        }
    }
    return ReleaseInfo(
        version = version,
        tagName = tag,
        body = body,
        htmlUrl = htmlUrl,
        apkAsset = apkAsset,
        sha256Asset = sha256Asset,
    )
}

sealed interface UpdatePhase {
    data object Idle : UpdatePhase
    data object Checking : UpdatePhase
    data class UpToDate(val latestVersion: String) : UpdatePhase
    data class Available(val release: ReleaseInfo, val skipped: Boolean = false) : UpdatePhase
    data class Downloading(
        val release: ReleaseInfo,
        val downloadedBytes: Long,
        val totalBytes: Long,
        val bytesPerSec: Long,
    ) : UpdatePhase
    data class Verifying(val release: ReleaseInfo) : UpdatePhase
    data class ReadyToInstall(val release: ReleaseInfo, val apkFile: File, val sha256: String) : UpdatePhase
    data class Installing(val release: ReleaseInfo, val apkFile: File, val sha256: String) : UpdatePhase
    data class CheckFailed(val message: String) : UpdatePhase
    data class DownloadFailed(
        val release: ReleaseInfo,
        val message: String,
        val downloadedBytes: Long,
        val totalBytes: Long,
    ) : UpdatePhase
    data class VerifyFailed(
        val release: ReleaseInfo,
        val expectedSha256: String?,
        val actualSha256: String,
        val message: String,
    ) : UpdatePhase
    data class InstallFailed(
        val release: ReleaseInfo,
        val apkFile: File,
        val sha256: String,
        val title: String,
        val detail: String,
    ) : UpdatePhase
}

data class UpdateUiState(
    val currentVersion: String,
    val currentVersionCode: Long,
    val checkOnStartup: Boolean,
    val lastCheckMs: Long,
    val phase: UpdatePhase = UpdatePhase.Idle,
) {
    /** Non-null when an unskipped newer version warrants a badge on Home and Settings. */
    val badgeVersion: String? get() = when (val p = phase) {
        is UpdatePhase.Available -> if (p.skipped) null else p.release.version
        is UpdatePhase.Downloading -> p.release.version
        is UpdatePhase.Verifying -> p.release.version
        is UpdatePhase.ReadyToInstall -> p.release.version
        is UpdatePhase.Installing -> p.release.version
        is UpdatePhase.DownloadFailed -> p.release.version
        is UpdatePhase.VerifyFailed -> p.release.version
        is UpdatePhase.InstallFailed -> p.release.version
        else -> null
    }
}

/**
 * Manages GitHub Release update checks, cancellable APK download into cache,
 * SHA256SUMS verification, and Android PackageInstaller session installation.
 */
class AppUpdater(context: Context) {
    private val appContext = context.applicationContext
    private val prefs = appContext.getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.Main.immediate)
    private val http = OkHttpClient.Builder()
        .connectTimeout(15, TimeUnit.SECONDS)
        .readTimeout(30, TimeUnit.SECONDS)
        .build()

    private val pkgVersion = readPackageVersion(appContext)
    private val _state = MutableStateFlow(
        UpdateUiState(
            currentVersion = pkgVersion.first,
            currentVersionCode = pkgVersion.second,
            checkOnStartup = prefs.getBoolean(KEY_CHECK_ON_STARTUP, true),
            lastCheckMs = prefs.getLong(KEY_LAST_CHECK_MS, 0L),
        ),
    )
    val state: StateFlow<UpdateUiState> = _state.asStateFlow()

    private var downloadJob: Job? = null
    private var awaitingInstallPermission = false

    fun setCheckOnStartup(enabled: Boolean) {
        prefs.edit().putBoolean(KEY_CHECK_ON_STARTUP, enabled).apply()
        _state.update { it.copy(checkOnStartup = enabled) }
    }

    /** Checks GitHub metadata at most once per day on app startup. */
    fun checkOnStartup() {
        val s = _state.value
        if (!s.checkOnStartup || s.phase !is UpdatePhase.Idle) return
        if (System.currentTimeMillis() - s.lastCheckMs < DAILY_INTERVAL_MS) return
        scope.launch { performCheck(silent = true) }
    }

    /** User-initiated check; surfaces network errors and ignores any skipped-version flag. */
    fun checkNow() {
        val phase = _state.value.phase
        if (phase is UpdatePhase.Checking || phase is UpdatePhase.Downloading ||
            phase is UpdatePhase.Verifying || phase is UpdatePhase.Installing
        ) return
        scope.launch { performCheck(silent = false) }
    }

    private suspend fun performCheck(silent: Boolean) {
        if (!silent) _state.update { it.copy(phase = UpdatePhase.Checking) }
        try {
            val release = withContext(Dispatchers.IO) { fetchLatestRelease() }
            val now = System.currentTimeMillis()
            prefs.edit().putLong(KEY_LAST_CHECK_MS, now).apply()
            val skipped = prefs.getString(KEY_SKIPPED_VERSION, null)
            val nextPhase = if (isNewerVersion(_state.value.currentVersion, release.version)) {
                UpdatePhase.Available(release, skipped = silent && release.version == skipped)
            } else {
                UpdatePhase.UpToDate(release.version)
            }
            _state.update { it.copy(lastCheckMs = now, phase = nextPhase) }
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            if (!silent) _state.update { it.copy(phase = UpdatePhase.CheckFailed(formatError(e))) }
        }
    }

    fun skipVersion(release: ReleaseInfo) {
        prefs.edit().putString(KEY_SKIPPED_VERSION, release.version).apply()
        _state.update { it.copy(phase = UpdatePhase.Available(release, skipped = true)) }
    }

    fun startDownload(release: ReleaseInfo) {
        val apkAsset = release.apkAsset
        if (apkAsset == null) {
            _state.update {
                it.copy(
                    phase = UpdatePhase.DownloadFailed(
                        release = release,
                        message = tr("This release doesn't include the installer {0}", apkAssetName(release.version)),
                        downloadedBytes = 0L,
                        totalBytes = 0L,
                    ),
                )
            }
            return
        }
        downloadJob?.cancel()
        downloadJob = scope.launch { downloadAndVerify(release, apkAsset) }
    }

    fun cancelDownload() {
        downloadJob?.cancel()
        downloadJob = null
    }

    fun deleteDownloadedApk() {
        val (release, file) = when (val p = _state.value.phase) {
            is UpdatePhase.ReadyToInstall -> p.release to p.apkFile
            is UpdatePhase.InstallFailed -> p.release to p.apkFile
            else -> return
        }
        file.delete()
        _state.update { it.copy(phase = UpdatePhase.Available(release, skipped = false)) }
    }

    fun canRequestPackageInstalls(): Boolean = appContext.packageManager.canRequestPackageInstalls()

    fun markAwaitingInstallPermission() {
        awaitingInstallPermission = true
    }

    /** Called when AboutUpdateScreen returns to foreground after visiting system settings. */
    fun resumeInstallIfPermitted() {
        if (!awaitingInstallPermission) return
        awaitingInstallPermission = false
        if (canRequestPackageInstalls()) installReadyApk()
    }

    fun installReadyApk() {
        val (release, apkFile, sha256) = when (val p = _state.value.phase) {
            is UpdatePhase.ReadyToInstall -> Triple(p.release, p.apkFile, p.sha256)
            is UpdatePhase.InstallFailed -> Triple(p.release, p.apkFile, p.sha256)
            else -> return
        }
        if (!apkFile.exists()) {
            startDownload(release)
            return
        }
        _state.update { it.copy(phase = UpdatePhase.Installing(release, apkFile, sha256)) }
        scope.launch {
            try {
                withContext(Dispatchers.IO) { commitPackageInstallerSession(apkFile) }
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                _state.update {
                    it.copy(
                        phase = UpdatePhase.InstallFailed(
                            release = release,
                            apkFile = apkFile,
                            sha256 = sha256,
                            title = tr("Install failed"),
                            detail = formatError(e),
                        ),
                    )
                }
            }
        }
    }

    fun resetInstallingToReady() {
        val p = _state.value.phase as? UpdatePhase.Installing ?: return
        _state.update { it.copy(phase = UpdatePhase.ReadyToInstall(p.release, p.apkFile, p.sha256)) }
    }

    internal fun onInstallResult(intent: Intent, activity: FragmentActivity?) {
        val p = _state.value.phase as? UpdatePhase.Installing ?: return
        val status = intent.getIntExtra(PackageInstaller.EXTRA_STATUS, PackageInstaller.STATUS_FAILURE)
        val rawMessage = intent.getStringExtra(PackageInstaller.EXTRA_STATUS_MESSAGE).orEmpty().trim()
        when (status) {
            PackageInstaller.STATUS_PENDING_USER_ACTION -> {
                val confirmIntent = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) {
                    intent.getParcelableExtra(Intent.EXTRA_INTENT, Intent::class.java)!!
                } else {
                    @Suppress("DEPRECATION")
                    intent.getParcelableExtra<Intent>(Intent.EXTRA_INTENT)!!
                }
                if (activity != null) {
                    activity.startActivity(confirmIntent)
                } else {
                    appContext.startActivity(confirmIntent.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK))
                }
            }
            PackageInstaller.STATUS_SUCCESS -> {
                p.apkFile.delete()
                _state.update { it.copy(phase = UpdatePhase.UpToDate(p.release.version)) }
            }
            PackageInstaller.STATUS_FAILURE_ABORTED -> {
                _state.update { it.copy(phase = UpdatePhase.ReadyToInstall(p.release, p.apkFile, p.sha256)) }
            }
            else -> {
                val title = when (status) {
                    PackageInstaller.STATUS_FAILURE_CONFLICT -> tr("Install conflict (possibly a signature mismatch)")
                    PackageInstaller.STATUS_FAILURE_STORAGE -> tr("Not enough storage")
                    PackageInstaller.STATUS_FAILURE_INCOMPATIBLE -> tr("The installer isn't compatible with this device")
                    PackageInstaller.STATUS_FAILURE_INVALID -> tr("Invalid installer")
                    PackageInstaller.STATUS_FAILURE_BLOCKED -> tr("The system blocked the install")
                    else -> tr("System install failed")
                }
                _state.update {
                    it.copy(
                        phase = UpdatePhase.InstallFailed(
                            release = p.release,
                            apkFile = p.apkFile,
                            sha256 = p.sha256,
                            title = title,
                            detail = rawMessage.ifEmpty { "PackageInstaller status=$status" },
                        ),
                    )
                }
            }
        }
    }

    private suspend fun downloadAndVerify(release: ReleaseInfo, apkAsset: ReleaseAsset) {
        val dir = File(appContext.cacheDir, "updates").apply { mkdirs() }
        dir.listFiles()?.forEach { it.delete() }
        val partFile = File(dir, "${apkAsset.name}.part")
        val finalFile = File(dir, apkAsset.name)
        var downloaded = 0L
        var total = apkAsset.size
        _state.update { it.copy(phase = UpdatePhase.Downloading(release, 0L, total, 0L)) }

        try {
            val actualSha256 = withContext(Dispatchers.IO) {
                val req = Request.Builder()
                    .url(apkAsset.downloadUrl)
                    .header("User-Agent", userAgent())
                    .get()
                    .build()
                val call = http.newCall(req)
                val cancelHandle = currentCoroutineContext().job.invokeOnCompletion {
                    if (it != null) call.cancel()
                }
                try {
                    call.execute().use { res ->
                        if (!res.isSuccessful) throw IOException("HTTP ${res.code}")
                        val body = res.body!!
                        val contentLength = body.contentLength()
                        if (contentLength > 0L) total = contentLength

                        val digest = MessageDigest.getInstance("SHA-256")
                        val buf = ByteArray(32 * 1024)
                        val startNs = System.nanoTime()
                        var lastEmitNs = 0L
                        partFile.outputStream().use { out ->
                            body.byteStream().use { input ->
                                while (true) {
                                    if (!currentCoroutineContext().isActive) throw CancellationException()
                                    val n = input.read(buf)
                                    if (n < 0) break
                                    out.write(buf, 0, n)
                                    digest.update(buf, 0, n)
                                    downloaded += n
                                    val nowNs = System.nanoTime()
                                    if (nowNs - lastEmitNs >= PROGRESS_INTERVAL_NS) {
                                        lastEmitNs = nowNs
                                        val elapsedSec = ((nowNs - startNs) / 1_000_000_000.0).coerceAtLeast(0.05)
                                        val bps = (downloaded / elapsedSec).toLong()
                                        _state.update {
                                            it.copy(phase = UpdatePhase.Downloading(release, downloaded, total, bps))
                                        }
                                    }
                                }
                            }
                        }
                        digest.digest().joinToString("") { "%02x".format(it) }
                    }
                } catch (e: IOException) {
                    if (!currentCoroutineContext().isActive) throw CancellationException(null, e)
                    throw e
                } finally {
                    cancelHandle.dispose()
                }
            }

            _state.update { it.copy(phase = UpdatePhase.Verifying(release)) }
            fun verifyFailed(expected: String?, message: String) {
                partFile.delete()
                _state.update { it.copy(phase = UpdatePhase.VerifyFailed(release, expected, actualSha256, message)) }
            }
            val sha256Asset = release.sha256Asset
                ?: return verifyFailed(null, tr("This release has no SHA256SUMS file; the installer was deleted and won't be opened."))
            val sumsText = try {
                withContext(Dispatchers.IO) { fetchText(sha256Asset.downloadUrl) }
            } catch (e: IOException) {
                return verifyFailed(null, tr("Couldn't get SHA256SUMS ({0}); the installer was deleted.", formatError(e)))
            }
            val expectedSha256 = parseSha256Sums(sumsText)[apkAsset.name]
                ?: return verifyFailed(null, tr("SHA256SUMS has no entry for {0}; the installer was deleted and won't be opened.", apkAsset.name))
            if (expectedSha256 != actualSha256) {
                return verifyFailed(expectedSha256, tr("The downloaded file's SHA-256 doesn't match SHA256SUMS; the damaged file was deleted and the installer won't be opened."))
            }
            check(partFile.renameTo(finalFile))
            _state.update { it.copy(phase = UpdatePhase.ReadyToInstall(release, finalFile, actualSha256)) }
        } catch (e: CancellationException) {
            partFile.delete()
            _state.update { it.copy(phase = UpdatePhase.Available(release, skipped = false)) }
            throw e
        } catch (e: Exception) {
            partFile.delete()
            _state.update {
                it.copy(
                    phase = UpdatePhase.DownloadFailed(
                        release = release,
                        message = formatError(e),
                        downloadedBytes = downloaded,
                        totalBytes = total,
                    ),
                )
            }
        }
    }

    private fun fetchLatestRelease(): ReleaseInfo {
        val req = Request.Builder()
            .url(GITHUB_LATEST_RELEASE_API)
            .header("Accept", "application/vnd.github+json")
            .header("User-Agent", userAgent())
            .get()
            .build()
        http.newCall(req).execute().use { res ->
            val body = res.body?.string().orEmpty()
            if (!res.isSuccessful) {
                val ghMsg = runCatching { JSONObject(body).optString("message") }.getOrDefault("")
                throw IOException(if (ghMsg.isNotBlank()) "HTTP ${res.code}: $ghMsg" else "HTTP ${res.code}")
            }
            return parseReleaseJson(body)
        }
    }

    private fun fetchText(url: String): String {
        val req = Request.Builder()
            .url(url)
            .header("User-Agent", userAgent())
            .get()
            .build()
        http.newCall(req).execute().use { res ->
            val body = res.body?.string().orEmpty()
            if (!res.isSuccessful) throw IOException("HTTP ${res.code}")
            return body
        }
    }

    private fun commitPackageInstallerSession(apkFile: File) {
        val installer = appContext.packageManager.packageInstaller
        val params = PackageInstaller.SessionParams(PackageInstaller.SessionParams.MODE_FULL_INSTALL).apply {
            setAppPackageName(appContext.packageName)
            setSize(apkFile.length())
            setRequireUserAction(PackageInstaller.SessionParams.USER_ACTION_REQUIRED)
        }
        val sessionId = installer.createSession(params)
        try {
            installer.openSession(sessionId).use { session ->
                session.openWrite(apkFile.name, 0, apkFile.length()).use { out ->
                    apkFile.inputStream().use { input -> input.copyTo(out, bufferSize = 64 * 1024) }
                    session.fsync(out)
                }
                val callback = Intent(appContext, InstallResultReceiver::class.java).apply {
                    action = InstallResultReceiver.ACTION
                }
                val pi = PendingIntent.getBroadcast(
                    appContext,
                    sessionId,
                    callback,
                    PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_MUTABLE,
                )
                session.commit(pi.intentSender)
            }
        } catch (e: Exception) {
            runCatching { installer.abandonSession(sessionId) }
            throw e
        }
    }

    private fun userAgent(): String = "Trizano-Android/${_state.value.currentVersion}"

    private companion object {
        const val PREFS_NAME = "trizano_update"
        const val KEY_CHECK_ON_STARTUP = "check_on_startup"
        const val KEY_LAST_CHECK_MS = "last_check_ms"
        const val KEY_SKIPPED_VERSION = "skipped_version"
        const val DAILY_INTERVAL_MS = 24L * 60 * 60 * 1000
        const val PROGRESS_INTERVAL_NS = 150_000_000L
    }
}

/** Receives PackageInstaller session status callbacks and forwards them to [AppUpdater]. */
class InstallResultReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) {
        val app = context.applicationContext as TrizanoApp
        app.updater.onInstallResult(intent, app.activity)
    }

    companion object {
        const val ACTION = "top.onemolchuan.code.action.INSTALL_RESULT"
    }
}

private fun readPackageVersion(context: Context): Pair<String, Long> {
    val info = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) {
        context.packageManager.getPackageInfo(context.packageName, PackageManager.PackageInfoFlags.of(0))
    } else {
        @Suppress("DEPRECATION")
        context.packageManager.getPackageInfo(context.packageName, 0)
    }
    return info.versionName!! to info.longVersionCode
}

private fun formatError(e: Exception): String {
    val msg = e.message?.takeIf { it.isNotBlank() }
    return when {
        e.javaClass == IOException::class.java && msg != null -> msg
        msg != null -> "${e.javaClass.simpleName}: $msg"
        else -> e.javaClass.simpleName
    }
}
