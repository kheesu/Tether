package io.github.kheesu.tether.ui

import android.annotation.SuppressLint
import android.content.Intent
import android.graphics.Bitmap
import android.net.Uri
import android.view.ViewGroup
import android.webkit.WebChromeClient
import android.webkit.WebResourceError
import android.webkit.WebResourceRequest
import android.webkit.WebSettings
import android.webkit.WebView
import android.webkit.WebViewClient
import androidx.activity.compose.BackHandler
import androidx.compose.foundation.background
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
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.ArrowBack
import androidx.compose.material.icons.automirrored.filled.ArrowForward
import androidx.compose.material.icons.automirrored.outlined.OpenInNew
import androidx.compose.material.icons.filled.Refresh
import androidx.compose.material.icons.outlined.MyLocation
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableFloatStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.viewinterop.AndroidView
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.awaitCancellation
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import io.github.kheesu.tether.net.Hub
import io.github.kheesu.tether.net.PreviewForwarder
import io.github.kheesu.tether.state.AppState
import io.github.kheesu.tether.state.Store
import io.github.kheesu.tether.state.timelineKey
import io.github.kheesu.tether.tr

/**
 * Fullscreen local-rendered web preview backed by a same-port 127.0.0.1:<port>
 * PreviewService.Dial tunnel, with tap-element and long-press-region annotation.
 */
@Composable
fun PreviewScreen(store: Store, hub: Hub, state: AppState, route: Route.Preview, nav: Nav) {
    val context = LocalContext.current
    val density = LocalDensity.current
    val scope = rememberCoroutineScope()
    val snackbar = LocalSnackbar.current
    val extra = LocalExtra.current

    val initialUrl = "http://127.0.0.1:${route.port}/"
    val pendingCount = state.webAnnotations[timelineKey(route.nodeId, route.sessionName)]?.size ?: 0

    var lease by remember(route.nodeId, route.port) { mutableStateOf<PreviewForwarder.Lease?>(null) }
    var forwardError by remember(route.nodeId, route.port) { mutableStateOf<String?>(null) }

    LaunchedEffect(route.nodeId, route.port) {
        var acquired: PreviewForwarder.Lease? = null
        try {
            withContext(Dispatchers.IO) {
                acquired = hub.previewForwarder.acquire(route.nodeId, route.port)
            }
            lease = acquired
            awaitCancellation()
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            forwardError = reason(e)
        } finally {
            lease = null
            acquired?.close()
        }
    }

    var webViewRef by remember { mutableStateOf<WebView?>(null) }
    var currentUrl by remember(route.nodeId, route.port) { mutableStateOf(initialUrl) }
    var pageTitle by remember(route.nodeId, route.port) { mutableStateOf(route.title) }
    var canGoBack by remember { mutableStateOf(false) }
    var canGoForward by remember { mutableStateOf(false) }
    var loading by remember { mutableStateOf(true) }
    var loadError by remember { mutableStateOf<String?>(null) }
    var webViewScale by remember { mutableFloatStateOf(density.density) }

    var annotating by remember { mutableStateOf(false) }
    var pendingCapture by remember { mutableStateOf<PendingPreviewCapture?>(null) }
    var capturing by remember { mutableStateOf(false) }

    BackHandler(enabled = annotating || canGoBack) {
        when {
            pendingCapture != null -> pendingCapture = null
            annotating -> annotating = false
            canGoBack -> webViewRef?.goBack()
        }
    }

    fun launchCapture(block: suspend (WebView) -> CaptureOutcome) {
        val view = webViewRef ?: return
        if (capturing) return
        scope.launch {
            capturing = true
            try {
                when (val outcome = block(view)) {
                    is CaptureOutcome.Ready -> pendingCapture = outcome.capture
                    is CaptureOutcome.Empty -> snackbar.showSnackbar(outcome.message)
                }
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                snackbar.showSnackbar(tr("Couldn't capture the annotation: {0}", reason(e)))
            } finally {
                capturing = false
            }
        }
    }

    Column(Modifier.fillMaxSize().background(MaterialTheme.colorScheme.background).statusBarsPadding().navigationBarsPadding()) {
        // Top bar: Back, Title/URL, Open external, Annotate toggle
        Row(
            Modifier.fillMaxWidth().padding(start = 10.dp, end = 10.dp, top = 6.dp, bottom = 4.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(6.dp),
        ) {
            Box {
                RoundIconBtn(Icons.AutoMirrored.Filled.ArrowBack, tr("Back to session"), nav::back, size = 38.dp, iconSize = 19.dp)
                if (pendingCount > 0) {
                    Box(
                        Modifier.align(Alignment.TopEnd).clip(CircleShape).background(MaterialTheme.colorScheme.primary).padding(horizontal = 5.dp, vertical = 1.dp),
                        contentAlignment = Alignment.Center,
                    ) {
                        Text(if (pendingCount > 9) "9+" else pendingCount.toString(), style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.onPrimary)
                    }
                }
            }
            Column(Modifier.weight(1f)) {
                Text(pageTitle.ifBlank { route.title.ifBlank { ":${route.port}" } }, style = MaterialTheme.typography.titleSmall, maxLines = 1, overflow = TextOverflow.Ellipsis)
                Text(currentUrl, style = Mono, color = MaterialTheme.colorScheme.onSurfaceVariant, maxLines = 1, overflow = TextOverflow.Ellipsis)
            }
            RoundIconBtn(
                icon = Icons.AutoMirrored.Outlined.OpenInNew,
                contentDescription = tr("Open in system browser"),
                onClick = {
                    val intent = Intent(Intent.ACTION_VIEW, Uri.parse(currentUrl))
                    runCatching { context.startActivity(intent) }.onFailure {
                        scope.launch { snackbar.showSnackbar(tr("Couldn't open the system browser: {0}", it.message ?: "")) }
                    }
                },
                size = 36.dp,
                iconSize = 18.dp,
                enabled = lease != null,
            )
            PillChip(
                label = if (annotating) tr("Exit annotation") else tr("Annotate"),
                onClick = {
                    if (annotating) {
                        annotating = false
                        pendingCapture = null
                    } else {
                        annotating = true
                    }
                },
                leading = {
                    Icon(
                        Icons.Outlined.MyLocation,
                        contentDescription = null,
                        modifier = Modifier.size(14.dp),
                        tint = if (annotating) MaterialTheme.colorScheme.onPrimary else MaterialTheme.colorScheme.onSurface,
                    )
                },
                textColor = if (annotating) MaterialTheme.colorScheme.onPrimary else MaterialTheme.colorScheme.onSurface,
                containerColor = if (annotating) MaterialTheme.colorScheme.primary else extra.raised,
                borderColor = if (annotating) MaterialTheme.colorScheme.primary else extra.ring,
            )
        }

        // Secondary navigation bar: back, forward, reload
        Row(
            Modifier.fillMaxWidth().padding(horizontal = 8.dp, vertical = 2.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(2.dp),
        ) {
            IconButton(onClick = { webViewRef?.goBack() }, enabled = canGoBack, modifier = Modifier.size(34.dp)) {
                Icon(Icons.AutoMirrored.Filled.ArrowBack, contentDescription = tr("Go back"), modifier = Modifier.size(18.dp))
            }
            IconButton(onClick = { webViewRef?.goForward() }, enabled = canGoForward, modifier = Modifier.size(34.dp)) {
                Icon(Icons.AutoMirrored.Filled.ArrowForward, contentDescription = tr("Forward"), modifier = Modifier.size(18.dp))
            }
            IconButton(
                onClick = { loadError = null; webViewRef?.reload() },
                enabled = lease != null,
                modifier = Modifier.size(34.dp),
            ) {
                Icon(Icons.Filled.Refresh, contentDescription = tr("Refresh"), modifier = Modifier.size(18.dp))
            }
            Spacer(Modifier.width(4.dp))
            Text(
                if (annotating) tr("Annotation mode: tap to pick an element, long-press and drag to select an area") else "127.0.0.1:${route.port}",
                style = MaterialTheme.typography.labelSmall,
                color = if (annotating) MaterialTheme.colorScheme.primary else MaterialTheme.colorScheme.onSurfaceVariant,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
                modifier = Modifier.weight(1f),
            )
        }

        if (loading && lease != null) {
            LinearProgressIndicator(Modifier.fillMaxWidth().height(2.dp))
        } else {
            HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant)
        }

        Box(Modifier.weight(1f).fillMaxWidth()) {
            when {
                forwardError != null -> {
                    Column(
                        Modifier.fillMaxSize().padding(24.dp),
                        verticalArrangement = Arrangement.Center,
                        horizontalAlignment = Alignment.CenterHorizontally,
                    ) {
                        Text(forwardError!!, style = MaterialTheme.typography.bodyLarge, color = MaterialTheme.colorScheme.error)
                        Spacer(Modifier.height(14.dp))
                        OutlinedButton(onClick = nav::back, shape = CircleShape) { Text(tr("Back")) }
                    }
                }
                lease == null -> {
                    Box(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
                        Column(horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(10.dp)) {
                            CircularProgressIndicator(Modifier.size(24.dp))
                            Muted(tr("Setting up local forwarding 127.0.0.1:{0}…", route.port))
                        }
                    }
                }
                else -> {
                    PreviewWebView(
                        url = initialUrl,
                        onWebViewReady = { webViewRef = it },
                        onUrlChanged = { url, back, fwd -> currentUrl = url; canGoBack = back; canGoForward = fwd },
                        onTitleChanged = { title -> if (title.isNotBlank()) pageTitle = title },
                        onLoadingChanged = { loading = it },
                        onScaleChanged = { newScale -> if (newScale > 0f) webViewScale = newScale },
                        onMainFrameError = { loadError = it },
                    )
                    if (loadError != null) {
                        Row(
                            Modifier.align(Alignment.TopCenter).fillMaxWidth().background(MaterialTheme.colorScheme.errorContainer).padding(horizontal = 12.dp, vertical = 8.dp),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                        ) {
                            Text(loadError!!, Modifier.weight(1f), style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onErrorContainer)
                            TextButton(
                                onClick = { loadError = null; webViewRef?.reload() },
                                contentPadding = PaddingValues(horizontal = 8.dp, vertical = 0.dp),
                            ) { Text(tr("Retry")) }
                        }
                    }
                    if (annotating) {
                        PreviewAnnotationOverlay(
                            highlightPx = pendingCapture?.highlightPx,
                            capturing = capturing,
                            onClearPending = { pendingCapture = null },
                            onTap = { pt ->
                                launchCapture { view -> captureTapAnnotation(view, pt.x, pt.y, currentUrl, webViewScale, density.density) }
                            },
                            onRegion = { left, top, width, height ->
                                launchCapture { view -> captureRegionAnnotation(view, left, top, width, height, currentUrl, webViewScale, density.density) }
                            },
                        )
                    }
                }
            }
        }
    }

    pendingCapture?.let { cap ->
        AnnotationCommentSheet(
            capture = cap,
            onDismiss = { pendingCapture = null },
            onSubmit = { comment, includeShot ->
                try {
                    val count = submitPreviewAnnotation(hub, store, route.nodeId, route.sessionName, cap, comment, includeShot)
                    pendingCapture = null
                    snackbar.showSnackbar(tr("Added annotation #{0}", count))
                } catch (e: CancellationException) {
                    throw e
                } catch (e: Exception) {
                    snackbar.showSnackbar(tr("Couldn't upload the annotation screenshot: {0}", reason(e)))
                }
            },
        )
    }
}

@SuppressLint("SetJavaScriptEnabled")
@Composable
private fun PreviewWebView(
    url: String,
    onWebViewReady: (WebView?) -> Unit,
    onUrlChanged: (url: String, canGoBack: Boolean, canGoForward: Boolean) -> Unit,
    onTitleChanged: (String) -> Unit,
    onLoadingChanged: (Boolean) -> Unit,
    onScaleChanged: (Float) -> Unit,
    onMainFrameError: (String?) -> Unit,
) {
    var holder by remember { mutableStateOf<WebView?>(null) }

    DisposableEffect(Unit) {
        onDispose {
            onWebViewReady(null)
            holder?.apply { stopLoading(); destroy() }
            holder = null
        }
    }

    AndroidView(
        modifier = Modifier.fillMaxSize(),
        factory = { ctx ->
            WebView(ctx).apply {
                layoutParams = ViewGroup.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.MATCH_PARENT)
                settings.javaScriptEnabled = true
                settings.domStorageEnabled = true
                settings.builtInZoomControls = true
                settings.displayZoomControls = false
                settings.useWideViewPort = true
                settings.loadWithOverviewMode = true
                settings.mixedContentMode = WebSettings.MIXED_CONTENT_COMPATIBILITY_MODE
                webViewClient = object : WebViewClient() {
                    override fun shouldOverrideUrlLoading(view: WebView, request: WebResourceRequest): Boolean = false
                    override fun onPageStarted(view: WebView, pageUrl: String?, favicon: Bitmap?) {
                        onMainFrameError(null)
                        onLoadingChanged(true)
                        onUrlChanged(pageUrl ?: url, view.canGoBack(), view.canGoForward())
                    }
                    override fun onPageFinished(view: WebView, pageUrl: String?) {
                        onLoadingChanged(false)
                        onUrlChanged(pageUrl ?: url, view.canGoBack(), view.canGoForward())
                        view.title?.let(onTitleChanged)
                    }
                    override fun doUpdateVisitedHistory(view: WebView, pageUrl: String?, isReload: Boolean) {
                        if (pageUrl != null) onUrlChanged(pageUrl, view.canGoBack(), view.canGoForward())
                    }
                    override fun onScaleChanged(view: WebView, oldScale: Float, newScale: Float) = onScaleChanged(newScale)
                    override fun onReceivedError(view: WebView, request: WebResourceRequest, error: WebResourceError) {
                        if (request.isForMainFrame) {
                            onLoadingChanged(false)
                            onMainFrameError(tr("The page failed to load: {0}", error.description))
                        }
                    }
                }
                webChromeClient = object : WebChromeClient() {
                    override fun onReceivedTitle(view: WebView?, title: String?) { if (title != null) onTitleChanged(title) }
                    override fun onProgressChanged(view: WebView?, newProgress: Int) = onLoadingChanged(newProgress < 100)
                }
                loadUrl(url)
                holder = this
                onWebViewReady(this)
            }
        },
    )
}
