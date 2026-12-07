package top.onemolchuan.code.ui

import androidx.activity.compose.BackHandler
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.ArrowBack
import androidx.compose.material.icons.automirrored.filled.KeyboardArrowRight
import androidx.compose.material.icons.filled.Check
import androidx.compose.material.icons.filled.Close
import androidx.compose.material.icons.filled.Refresh
import androidx.compose.material.icons.filled.Search
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.LocalClipboardManager
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import com.connectrpc.getOrThrow
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.withContext
import trizano.node.v1.Commit
import trizano.node.v1.FileInfo
import trizano.node.v1.FileMatch
import trizano.node.v1.GitChange
import trizano.node.v1.GitDiffScope
import trizano.node.v1.GitFile
import trizano.node.v1.GitStatus
import trizano.node.v1.ReadFileResponse
import trizano.node.v1.getGitDiffRequest
import trizano.node.v1.getGitStatusRequest
import trizano.node.v1.listCommitsRequest
import trizano.node.v1.listDirectoryRequest
import trizano.node.v1.readFileRequest
import trizano.node.v1.searchFilesRequest
import top.onemolchuan.code.net.Hub
import top.onemolchuan.code.tr

enum class WorkspaceToolTab(val label: String) {
    DIFF("Diff"),
    FILES(tr("Files")),
}

private enum class DiffViewFilter(val label: String) {
    ALL(tr("All changes")),
    UNSTAGED(tr("Unstaged")),
    STAGED(tr("Staged")),
    COMMITS(tr("Commit history")),
}

internal enum class DiffLineKind { HEADER, HUNK, ADD, DELETE, CONTEXT }

internal data class ParsedDiffLine(
    val kind: DiffLineKind,
    val oldLine: Int?,
    val newLine: Int?,
    val text: String,
)

private val HUNK_RE = Regex("""^@@ -(\d+)(?:,\d+)? \+(\d+)(?:,\d+)? @@""")

/** Parses a unified diff patch into numbered rows for native Android rendering. */
internal fun parseUnifiedDiff(diff: String, maxLines: Int = 1200): List<ParsedDiffLine> {
    val out = ArrayList<ParsedDiffLine>()
    var oldNo = 0
    var newNo = 0
    var inHunk = false
    for (line in diff.lineSequence().take(maxLines)) {
        when {
            line.startsWith("diff --git") || line.startsWith("index ") || line.startsWith("--- ") || line.startsWith("+++ ") || line.startsWith("new file") || line.startsWith("deleted file") || line.startsWith("rename ") -> {
                inHunk = false
                out += ParsedDiffLine(DiffLineKind.HEADER, null, null, line)
            }
            line.startsWith("@@") -> {
                val m = HUNK_RE.find(line)
                if (m != null) {
                    oldNo = m.groupValues[1].toIntOrNull() ?: 1
                    newNo = m.groupValues[2].toIntOrNull() ?: 1
                    inHunk = true
                }
                out += ParsedDiffLine(DiffLineKind.HUNK, null, null, line)
            }
            inHunk && line.startsWith("+") -> {
                out += ParsedDiffLine(DiffLineKind.ADD, null, newNo++, line)
            }
            inHunk && line.startsWith("-") -> {
                out += ParsedDiffLine(DiffLineKind.DELETE, oldNo++, null, line)
            }
            inHunk && line.startsWith("\\") -> {
                out += ParsedDiffLine(DiffLineKind.HEADER, null, null, line)
            }
            inHunk -> {
                out += ParsedDiffLine(DiffLineKind.CONTEXT, oldNo++, newNo++, line)
            }
            else -> {
                out += ParsedDiffLine(DiffLineKind.CONTEXT, null, null, line)
            }
        }
    }
    return out
}

/**
 * Fullscreen mobile Workspace Inspector combining:
 * - **Diff tab**: Git branch status, changed files with + / - stats, commit history & line-numbered unified diff viewer.
 * - **Files tab**: Directory browser, fuzzy file search, code viewer with line numbers, Markdown preview, and zoomable image preview!
 */
@Composable
fun WorkspaceToolsScreen(
    hub: Hub,
    route: Route.WorkspaceTools,
    nav: Nav,
) {
    var activeTab by rememberSaveable { mutableStateOf(route.initialTab) }
    var previewFilePath by rememberSaveable { mutableStateOf(route.initialFilePath) }
    var reloadNonce by remember { mutableIntStateOf(0) }

    Column(
        Modifier
            .fillMaxSize()
            .background(MaterialTheme.colorScheme.background)
            .statusBarsPadding()
            .navigationBarsPadding(),
    ) {
        // Unified floating top bar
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
                Text(
                    route.workspaceTitle.ifBlank { tr("Workspaces") },
                    style = MaterialTheme.typography.titleMedium,
                    color = MaterialTheme.colorScheme.onBackground,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
                Muted(if (activeTab == WorkspaceToolTab.DIFF) tr("Git changes and diffs") else tr("Browse directories and preview files"))
            }
            SegmentedPill(
                options = WorkspaceToolTab.entries.map { it to it.label },
                selected = activeTab,
                onSelect = { activeTab = it },
                modifier = Modifier.width(136.dp),
                height = 36.dp,
            )
            RoundIconBtn(
                icon = Icons.Filled.Refresh,
                contentDescription = tr("Refresh"),
                onClick = { reloadNonce++ },
                size = 38.dp,
            )
        }

        when (activeTab) {
            WorkspaceToolTab.DIFF -> DiffBrowserPane(
                hub = hub,
                nodeId = route.nodeId,
                workspace = route.workspace,
                reloadNonce = reloadNonce,
                onOpenFilePreview = { relPath ->
                    previewFilePath = relPath
                    activeTab = WorkspaceToolTab.FILES
                },
            )
            WorkspaceToolTab.FILES -> FilesBrowserPane(
                hub = hub,
                nodeId = route.nodeId,
                workspace = route.workspace,
                reloadNonce = reloadNonce,
                openPath = previewFilePath,
                onOpenPathChange = { previewFilePath = it },
            )
        }
    }
}

@Composable
private fun DiffBrowserPane(
    hub: Hub,
    nodeId: String,
    workspace: String,
    reloadNonce: Int,
    onOpenFilePreview: (String) -> Unit,
) {
    val gitApi = remember(hub, nodeId) { hub.node(nodeId).git }
    var filter by rememberSaveable { mutableStateOf(DiffViewFilter.ALL) }
    var search by rememberSaveable { mutableStateOf("") }
    var status by remember { mutableStateOf<GitStatus?>(null) }
    var commits by remember { mutableStateOf<List<Commit>>(emptyList()) }
    var loading by remember { mutableStateOf(true) }
    var error by remember { mutableStateOf<String?>(null) }

    // Active detail view: either a changed file path or a commit sha
    var selectedFile by remember { mutableStateOf<GitFile?>(null) }
    var selectedCommit by remember { mutableStateOf<Commit?>(null) }
    var diffText by remember { mutableStateOf<String?>(null) }
    var diffTruncated by remember { mutableStateOf(false) }
    var diffLoading by remember { mutableStateOf(false) }

    BackHandler(enabled = selectedFile != null || selectedCommit != null) {
        selectedFile = null
        selectedCommit = null
        diffText = null
    }

    LaunchedEffect(nodeId, workspace, reloadNonce) {
        loading = true
        error = null
        try {
            val st = gitApi.getGitStatus(getGitStatusRequest { this.workspace = workspace }).getOrThrow().status
            status = st
            if (st.repository) {
                commits = runCatching {
                    gitApi.listCommits(listCommitsRequest { this.workspace = workspace; limit = 25 }).getOrThrow().commitsList
                }.getOrDefault(emptyList())
            }
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            error = reason(e)
        } finally {
            loading = false
        }
    }

    LaunchedEffect(selectedFile, selectedCommit, filter, reloadNonce) {
        val f = selectedFile
        val c = selectedCommit
        if (f == null && c == null) {
            diffText = null
            return@LaunchedEffect
        }
        diffLoading = true
        diffText = null
        try {
            val res = gitApi.getGitDiff(getGitDiffRequest {
                this.workspace = workspace
                if (c != null) {
                    commit = c.sha
                } else if (f != null) {
                    path = f.path
                    scope = when (filter) {
                        DiffViewFilter.STAGED -> GitDiffScope.GIT_DIFF_SCOPE_STAGED
                        DiffViewFilter.UNSTAGED -> GitDiffScope.GIT_DIFF_SCOPE_UNSTAGED
                        else -> GitDiffScope.GIT_DIFF_SCOPE_UNSPECIFIED
                    }
                }
            }).getOrThrow()
            diffText = res.unifiedDiff
            diffTruncated = res.truncated
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            diffText = tr("Couldn't read the diff: {0}", reason(e))
            diffTruncated = false
        } finally {
            diffLoading = false
        }
    }

    // Detail Diff screen for a selected file or commit
    if (selectedFile != null || selectedCommit != null) {
        val f = selectedFile
        val c = selectedCommit
        var wrap by rememberSaveable { mutableStateOf(false) }
        val extra = LocalExtra.current
        Column(Modifier.fillMaxSize().padding(horizontal = 14.dp)) {
            Row(
                Modifier.fillMaxWidth().padding(bottom = 8.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                PillChip(
                    label = tr("← List"),
                    onClick = {
                        selectedFile = null
                        selectedCommit = null
                        diffText = null
                    },
                    containerColor = extra.raised,
                    borderColor = extra.ring,
                )
                Column(Modifier.weight(1f)) {
                    Text(
                        f?.path?.substringAfterLast('/') ?: c?.subject.orEmpty(),
                        style = MaterialTheme.typography.titleSmall,
                        color = MaterialTheme.colorScheme.onBackground,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                    Muted(f?.path ?: "${c?.shortSha.orEmpty()} · ${c?.author.orEmpty()}")
                }
                PillChip(
                    label = if (wrap) tr("Wrap") else tr("Scroll"),
                    onClick = { wrap = !wrap },
                )
                if (f != null && f.unstaged != GitChange.GIT_CHANGE_DELETED && f.staged != GitChange.GIT_CHANGE_DELETED) {
                    val wsPath = status?.prefix?.let { pfx ->
                        if (pfx.isNotEmpty() && f.path.startsWith(pfx)) f.path.removePrefix(pfx) else f.path
                    } ?: f.path
                    PillChip(
                        label = tr("Preview"),
                        onClick = { onOpenFilePreview(wsPath) },
                        textColor = MaterialTheme.colorScheme.onPrimary,
                        containerColor = MaterialTheme.colorScheme.primary,
                        borderColor = Color.Transparent,
                    )
                }
            }
            if (diffLoading) {
                Box(Modifier.weight(1f).fillMaxWidth(), contentAlignment = Alignment.Center) {
                    CircularProgressIndicator(Modifier.size(24.dp))
                }
            } else if (f != null && f.binary && isImagePathOrMime(f.path)) {
                val wsPath = status?.prefix?.let { pfx ->
                    if (pfx.isNotEmpty() && f.path.startsWith(pfx)) f.path.removePrefix(pfx) else f.path
                } ?: f.path
                Column(Modifier.weight(1f).verticalScroll(rememberScrollState())) {
                    Muted(tr("Binary image file change preview:"), Modifier.padding(bottom = 8.dp))
                    MarkdownImageCard(src = wsPath, alt = f.path, hub = hub, nodeId = nodeId, workspace = workspace)
                }
            } else {
                val patch = diffText.orEmpty()
                if (patch.isBlank()) {
                    Box(Modifier.weight(1f).fillMaxWidth(), contentAlignment = Alignment.Center) {
                        Muted(tr("No text differences in this range"))
                    }
                } else {
                    Column(Modifier.weight(1f).verticalScroll(rememberScrollState())) {
                        if (diffTruncated) {
                            Muted(tr("The diff is large; truncated to 4 MiB of whole files."), Modifier.padding(bottom = 6.dp))
                        }
                        UnifiedDiffView(diff = patch, wrap = wrap)
                        Spacer(Modifier.height(16.dp))
                    }
                }
            }
        }
        return
    }

    // Overview list: status banner + scope filter + files / commits
    if (loading && status == null) {
        Box(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
            CircularProgressIndicator(Modifier.size(24.dp))
        }
        return
    }
    if (error != null && status == null) {
        Box(Modifier.fillMaxSize().padding(24.dp), contentAlignment = Alignment.Center) {
            Text(tr("Couldn't read the Git status: {0}", error), color = MaterialTheme.colorScheme.error)
        }
        return
    }
    val st = status
    if (st == null || !st.repository) {
        Box(Modifier.fillMaxSize().padding(24.dp), contentAlignment = Alignment.Center) {
            Column(horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(8.dp)) {
                Text(tr("This workspace isn't a Git repository"), style = MaterialTheme.typography.titleMedium)
                Muted(tr("Switch to \"Files\" at the top right to browse and preview workspace files."))
            }
        }
        return
    }

    val extra = LocalExtra.current
    val filteredFiles = remember(st.filesList, filter, search) {
        val q = search.trim()
        st.filesList.filter { f ->
            val scopeOk = when (filter) {
                DiffViewFilter.STAGED -> f.staged != GitChange.GIT_CHANGE_UNSPECIFIED
                DiffViewFilter.UNSTAGED -> f.unstaged != GitChange.GIT_CHANGE_UNSPECIFIED
                else -> true
            }
            val queryOk = q.isEmpty() || f.path.contains(q, ignoreCase = true)
            scopeOk && queryOk
        }
    }

    LazyColumn(
        Modifier.fillMaxSize(),
        contentPadding = PaddingValues(horizontal = 16.dp, vertical = 6.dp),
        verticalArrangement = Arrangement.spacedBy(10.dp),
    ) {
        // Branch summary card
        item(key = "branch-card") {
            SurfaceGroup {
                Row(
                    Modifier.fillMaxWidth().padding(horizontal = 14.dp, vertical = 12.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(10.dp),
                ) {
                    Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                        Text(
                            "⎇ ${st.branch.ifBlank { st.head.ifBlank { "HEAD" } }}",
                            style = MaterialTheme.typography.titleSmall,
                            color = MaterialTheme.colorScheme.onSurface,
                        )
                        val meta = buildList {
                            if (st.head.isNotBlank()) add(st.head)
                            if (st.upstream.isNotBlank()) add("→ ${st.upstream}")
                            if (st.ahead > 0) add("↑${st.ahead}")
                            if (st.behind > 0) add("↓${st.behind}")
                            add(tr("{0} changed files", st.filesCount))
                        }.joinToString(" · ")
                        Muted(meta)
                    }
                    Row(horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                        if (st.insertions > 0) Text("+${st.insertions}", style = Mono, color = extra.success, fontWeight = FontWeight.SemiBold)
                        if (st.deletions > 0) Text("-${st.deletions}", style = Mono, color = MaterialTheme.colorScheme.error, fontWeight = FontWeight.SemiBold)
                    }
                }
            }
        }

        item(key = "scope-seg") {
            SegmentedPill(
                options = DiffViewFilter.entries.map { it to it.label },
                selected = filter,
                onSelect = { filter = it },
                modifier = Modifier.fillMaxWidth(),
                height = 36.dp,
            )
        }

        if (filter == DiffViewFilter.COMMITS) {
            if (commits.isEmpty()) {
                item(key = "no-commits") { Muted(tr("No commits yet"), Modifier.padding(12.dp)) }
            } else {
                item(key = "commit-group") {
                    SurfaceGroup {
                        commits.forEachIndexed { idx, c ->
                            if (idx > 0) GroupDivider()
                            GroupRow(
                                title = c.subject.ifBlank { c.shortSha },
                                note = "${c.shortSha} · ${c.author} · ${ago(c.time)}",
                                chevron = true,
                                onClick = { selectedCommit = c },
                            )
                        }
                    }
                }
            }
        } else {
            if (st.filesCount > 4) {
                item(key = "diff-search") {
                    SearchPillField(
                        value = search,
                        onValueChange = { search = it },
                        placeholder = tr("Filter changed files…"),
                    )
                }
            }

            if (filteredFiles.isEmpty()) {
                item(key = "clean") {
                    Box(Modifier.fillMaxWidth().padding(vertical = 40.dp), contentAlignment = Alignment.Center) {
                        Column(horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(6.dp)) {
                            Text(tr("The workspace is clean"), style = MaterialTheme.typography.titleSmall)
                            Muted(tr("No uncommitted changes under this filter; switch to \"Commit history\" to see past diffs."))
                        }
                    }
                }
            } else {
                item(key = "files-group") {
                    SurfaceGroup {
                        filteredFiles.forEachIndexed { idx, f ->
                            if (idx > 0) GroupDivider(46.dp)
                            val ch = if (filter == DiffViewFilter.STAGED) f.staged else (f.unstaged.takeIf { it != GitChange.GIT_CHANGE_UNSPECIFIED } ?: f.staged)
                            val (badge, badgeColor) = gitChangeBadge(ch)
                            val fileName = f.path.substringAfterLast('/')
                            val dir = f.path.substringBeforeLast('/', "").takeIf { it != f.path }
                            Row(
                                Modifier
                                    .fillMaxWidth()
                                    .clickable { selectedFile = f }
                                    .padding(horizontal = 14.dp, vertical = 11.dp),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(10.dp),
                            ) {
                                Box(
                                    Modifier
                                        .size(24.dp)
                                        .clip(RoundedCornerShape(7.dp))
                                        .background(badgeColor.copy(alpha = 0.16f)),
                                    contentAlignment = Alignment.Center,
                                ) {
                                    Text(badge, style = MaterialTheme.typography.labelSmall, color = badgeColor, fontWeight = FontWeight.Bold)
                                }
                                Column(Modifier.weight(1f)) {
                                    Text(
                                        fileName,
                                        style = MaterialTheme.typography.bodyMedium,
                                        fontWeight = FontWeight.Medium,
                                        color = MaterialTheme.colorScheme.onSurface,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis,
                                    )
                                    if (!dir.isNullOrBlank()) {
                                        Text(
                                            dir,
                                            style = MaterialTheme.typography.labelSmall,
                                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                                            maxLines = 1,
                                            overflow = TextOverflow.Ellipsis,
                                        )
                                    }
                                }
                                if (f.binary) {
                                    Muted(if (isImagePathOrMime(f.path)) tr("Image") else tr("Binary"))
                                } else {
                                    Row(horizontalArrangement = Arrangement.spacedBy(5.dp)) {
                                        if (f.insertions > 0) Text("+${f.insertions}", style = MaterialTheme.typography.labelSmall, color = extra.success)
                                        if (f.deletions > 0) Text("-${f.deletions}", style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.error)
                                    }
                                }
                                Icon(Icons.AutoMirrored.Filled.KeyboardArrowRight, null, Modifier.size(16.dp), tint = MaterialTheme.colorScheme.onSurfaceVariant)
                            }
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun gitChangeBadge(change: GitChange): Pair<String, Color> {
    val extra = LocalExtra.current
    return when (change) {
        GitChange.GIT_CHANGE_ADDED -> "A" to extra.success
        GitChange.GIT_CHANGE_UNTRACKED -> "U" to extra.success
        GitChange.GIT_CHANGE_DELETED -> "D" to MaterialTheme.colorScheme.error
        GitChange.GIT_CHANGE_RENAMED -> "R" to MaterialTheme.colorScheme.primary
        GitChange.GIT_CHANGE_COPIED -> "C" to MaterialTheme.colorScheme.primary
        GitChange.GIT_CHANGE_CONFLICTED -> "!" to MaterialTheme.colorScheme.error
        else -> "M" to extra.warning
    }
}

/**
 * Crisp line-numbered unified diff view rendered in Maple Mono, used by both the Git Diff pane
 * and inline tool-call detail sheets.
 */
@Composable
fun UnifiedDiffView(
    diff: String,
    modifier: Modifier = Modifier,
    wrap: Boolean = false,
) {
    val extra = LocalExtra.current
    val cs = MaterialTheme.colorScheme
    val lines = remember(diff) { parseUnifiedDiff(diff) }
    @Suppress("DEPRECATION")
    val clipboard = LocalClipboardManager.current
    var copied by remember(diff) { mutableStateOf(false) }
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
            .border(1.dp, cs.outlineVariant, shape)
            .background(cs.surfaceContainer),
    ) {
        Row(
            Modifier
                .fillMaxWidth()
                .background(cs.surfaceContainerHigh)
                .padding(horizontal = 12.dp, vertical = 6.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.SpaceBetween,
        ) {
            Text(tr("unified diff · {0} lines", lines.size), style = MaterialTheme.typography.labelSmall, color = cs.onSurfaceVariant)
            Row(
                Modifier
                    .clip(RoundedCornerShape(6.dp))
                    .clickable {
                        clipboard.setText(AnnotatedString(diff))
                        copied = true
                    }
                    .padding(horizontal = 6.dp, vertical = 2.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(4.dp),
            ) {
                if (copied) Icon(Icons.Filled.Check, null, Modifier.size(12.dp), tint = extra.success)
                Text(
                    if (copied) tr("Copied") else tr("Copy patch"),
                    style = MaterialTheme.typography.labelSmall,
                    color = if (copied) extra.success else cs.onSurfaceVariant,
                )
            }
        }

        val innerMod = if (wrap) Modifier.fillMaxWidth() else Modifier.fillMaxWidth().horizontalScroll(rememberScrollState())
        Column(innerMod.padding(vertical = 6.dp)) {
            for (row in lines) {
                val bg = when (row.kind) {
                    DiffLineKind.ADD -> extra.diffAdd
                    DiffLineKind.DELETE -> extra.diffRemove
                    DiffLineKind.HUNK -> cs.primaryContainer.copy(alpha = 0.45f)
                    else -> Color.Transparent
                }
                val fg = when (row.kind) {
                    DiffLineKind.HUNK -> cs.primary
                    DiffLineKind.HEADER -> cs.onSurfaceVariant
                    else -> cs.onSurface
                }
                Row(
                    Modifier
                        .fillMaxWidth()
                        .background(bg)
                        .padding(horizontal = 8.dp, vertical = 1.dp),
                    verticalAlignment = Alignment.Top,
                ) {
                    if (row.kind != DiffLineKind.HEADER && row.kind != DiffLineKind.HUNK) {
                        val oldStr = row.oldLine?.toString().orEmpty().padStart(4, ' ')
                        val newStr = row.newLine?.toString().orEmpty().padStart(4, ' ')
                        Text(
                            "$oldStr $newStr ",
                            style = Mono,
                            color = cs.onSurfaceVariant.copy(alpha = 0.65f),
                        )
                    }
                    Text(
                        text = row.text,
                        style = Mono,
                        color = fg,
                        softWrap = wrap,
                    )
                }
            }
        }
    }
}

@Composable
private fun FilesBrowserPane(
    hub: Hub,
    nodeId: String,
    workspace: String,
    reloadNonce: Int,
    openPath: String?,
    onOpenPathChange: (String?) -> Unit,
) {
    val fileApi = remember(hub, nodeId) { hub.node(nodeId).files }
    var currentDir by rememberSaveable { mutableStateOf("") }
    var search by rememberSaveable { mutableStateOf("") }
    var entries by remember { mutableStateOf<List<FileInfo>>(emptyList()) }
    var searchMatches by remember { mutableStateOf<List<FileMatch>>(emptyList()) }
    var loading by remember { mutableStateOf(true) }
    var error by remember { mutableStateOf<String?>(null) }

    BackHandler(enabled = openPath != null || currentDir.isNotEmpty()) {
        if (openPath != null) {
            onOpenPathChange(null)
        } else if (currentDir.isNotEmpty()) {
            currentDir = currentDir.substringBeforeLast('/', "").takeIf { it != currentDir }.orEmpty()
        }
    }

    LaunchedEffect(nodeId, workspace, currentDir, reloadNonce) {
        loading = true
        error = null
        try {
            entries = fileApi.listDirectory(listDirectoryRequest {
                this.workspace = workspace
                this.path = currentDir
            }).getOrThrow().entriesList
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            error = reason(e)
        } finally {
            loading = false
        }
    }

    LaunchedEffect(nodeId, workspace, search) {
        val q = search.trim()
        if (q.isEmpty()) {
            searchMatches = emptyList()
            return@LaunchedEffect
        }
        delay(180)
        searchMatches = runCatching {
            fileApi.searchFiles(searchFilesRequest {
                this.workspace = workspace
                this.query = q
                limit = 40
            }).getOrThrow().matchesList
        }.getOrDefault(emptyList())
    }

    // File Preview view when a file is opened
    if (openPath != null) {
        FilePreviewPane(
            hub = hub,
            nodeId = nodeId,
            workspace = workspace,
            path = openPath,
            reloadNonce = reloadNonce,
            onBack = { onOpenPathChange(null) },
        )
        return
    }

    Column(Modifier.fillMaxSize()) {
        Column(
            Modifier.fillMaxWidth().padding(horizontal = 16.dp).padding(bottom = 8.dp),
            verticalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            SearchPillField(
                value = search,
                onValueChange = { search = it },
                placeholder = tr("Search workspace files (fuzzy)…"),
            )

            // Breadcrumbs
            if (search.isBlank()) {
                val segments = remember(currentDir) {
                    if (currentDir.isBlank()) emptyList() else currentDir.split('/').filter { it.isNotBlank() }
                }
                LazyRow(
                    horizontalArrangement = Arrangement.spacedBy(6.dp),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    item(key = "root") {
                        PillChip(
                            label = tr("Root"),
                            onClick = { currentDir = "" },
                            containerColor = if (currentDir.isEmpty()) MaterialTheme.colorScheme.primaryContainer else LocalExtra.current.chip,
                            textColor = if (currentDir.isEmpty()) MaterialTheme.colorScheme.onPrimaryContainer else MaterialTheme.colorScheme.onSurface,
                        )
                    }
                    segments.forEachIndexed { idx, seg ->
                        val target = segments.take(idx + 1).joinToString("/")
                        val isLast = idx == segments.lastIndex
                        item(key = "seg:$target") {
                            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(4.dp)) {
                                Text("/", style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                                PillChip(
                                    label = seg,
                                    onClick = { currentDir = target },
                                    containerColor = if (isLast) MaterialTheme.colorScheme.primaryContainer else LocalExtra.current.chip,
                                    textColor = if (isLast) MaterialTheme.colorScheme.onPrimaryContainer else MaterialTheme.colorScheme.onSurface,
                                )
                            }
                        }
                    }
                }
            }
        }

        if (search.isNotBlank()) {
            LazyColumn(
                Modifier.weight(1f),
                contentPadding = PaddingValues(horizontal = 16.dp, vertical = 4.dp),
            ) {
                if (searchMatches.isEmpty()) {
                    item { Muted(tr("No matching files"), Modifier.padding(16.dp)) }
                } else {
                    item {
                        SurfaceGroup {
                            searchMatches.forEachIndexed { idx, m ->
                                if (idx > 0) GroupDivider(46.dp)
                                FileEntryRow(
                                    name = m.path.substringAfterLast('/'),
                                    note = m.path.substringBeforeLast('/', "").takeIf { it != m.path },
                                    isDir = m.directory,
                                    isImage = !m.directory && isImagePathOrMime(m.path),
                                    ignored = false,
                                    sizeText = null,
                                    onClick = {
                                        if (m.directory) {
                                            search = ""
                                            currentDir = m.path
                                        } else {
                                            onOpenPathChange(m.path)
                                        }
                                    },
                                )
                            }
                        }
                    }
                }
            }
        } else if (loading && entries.isEmpty()) {
            Box(Modifier.weight(1f).fillMaxWidth(), contentAlignment = Alignment.Center) {
                CircularProgressIndicator(Modifier.size(24.dp))
            }
        } else if (error != null) {
            Box(Modifier.weight(1f).fillMaxWidth().padding(24.dp), contentAlignment = Alignment.Center) {
                Text(tr("Couldn't read the directory: {0}", error), color = MaterialTheme.colorScheme.error)
            }
        } else {
            LazyColumn(
                Modifier.weight(1f),
                contentPadding = PaddingValues(horizontal = 16.dp, vertical = 4.dp),
            ) {
                if (entries.isEmpty()) {
                    item { Muted(tr("This directory is empty"), Modifier.padding(16.dp)) }
                } else {
                    item {
                        SurfaceGroup {
                            entries.forEachIndexed { idx, entry ->
                                if (idx > 0) GroupDivider(46.dp)
                                val name = entry.path.substringAfterLast('/')
                                FileEntryRow(
                                    name = name,
                                    note = if (entry.symlink) tr("Symbolic link") else null,
                                    isDir = entry.directory,
                                    isImage = !entry.directory && isImagePathOrMime(entry.path),
                                    ignored = entry.ignored,
                                    sizeText = if (entry.directory) null else formatBytes(entry.size),
                                    onClick = {
                                        if (entry.directory) currentDir = entry.path
                                        else onOpenPathChange(entry.path)
                                    },
                                )
                            }
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun FileEntryRow(
    name: String,
    note: String?,
    isDir: Boolean,
    isImage: Boolean,
    ignored: Boolean,
    sizeText: String?,
    onClick: () -> Unit,
) {
    val cs = MaterialTheme.colorScheme
    val extra = LocalExtra.current
    val alpha = if (ignored) 0.52f else 1f
    val (tag, tagBg, tagFg) = when {
        isDir -> Triple("DIR", cs.primaryContainer, cs.onPrimaryContainer)
        isImage -> Triple("IMG", extra.clay.copy(alpha = 0.18f), extra.clay)
        name.endsWith(".md", true) -> Triple("MD", extra.success.copy(alpha = 0.16f), extra.success)
        else -> Triple(name.substringAfterLast('.', "TXT").uppercase().take(3), extra.chip, cs.onSurfaceVariant)
    }
    Row(
        Modifier
            .fillMaxWidth()
            .clickable(onClick = onClick)
            .padding(horizontal = 14.dp, vertical = 11.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(10.dp),
    ) {
        Box(
            Modifier
                .width(34.dp)
                .height(22.dp)
                .clip(RoundedCornerShape(6.dp))
                .background(tagBg),
            contentAlignment = Alignment.Center,
        ) {
            Text(tag, style = MaterialTheme.typography.labelSmall, color = tagFg, fontWeight = FontWeight.SemiBold, maxLines = 1)
        }
        Column(Modifier.weight(1f)) {
            Text(
                name,
                style = MaterialTheme.typography.bodyMedium,
                fontWeight = if (isDir) FontWeight.SemiBold else FontWeight.Normal,
                color = cs.onSurface.copy(alpha = alpha),
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
            )
            if (!note.isNullOrBlank()) {
                Text(note, style = MaterialTheme.typography.labelSmall, color = cs.onSurfaceVariant.copy(alpha = alpha), maxLines = 1, overflow = TextOverflow.Ellipsis)
            }
        }
        if (!sizeText.isNullOrBlank()) {
            Text(sizeText, style = MaterialTheme.typography.labelSmall, color = cs.onSurfaceVariant)
        }
        Icon(Icons.AutoMirrored.Filled.KeyboardArrowRight, null, Modifier.size(16.dp), tint = cs.onSurfaceVariant)
    }
}

@Composable
private fun FilePreviewPane(
    hub: Hub,
    nodeId: String,
    workspace: String,
    path: String,
    reloadNonce: Int,
    onBack: () -> Unit,
) {
    val fileApi = remember(hub, nodeId) { hub.node(nodeId).files }
    var meta by remember(path) { mutableStateOf<ReadFileResponse?>(null) }
    var bitmap by remember(path) { mutableStateOf<ImageBitmap?>(null) }
    var loading by remember(path) { mutableStateOf(true) }
    var error by remember(path) { mutableStateOf<String?>(null) }
    var renderMarkdown by rememberSaveable(path) { mutableStateOf(path.endsWith(".md", true) || path.endsWith(".mdx", true)) }
    var wrap by rememberSaveable { mutableStateOf(false) }
    var fullscreenImage by remember { mutableStateOf(false) }
    @Suppress("DEPRECATION")
    val clipboard = LocalClipboardManager.current
    var copied by remember(path) { mutableStateOf(false) }

    LaunchedEffect(copied) {
        if (copied) {
            delay(1_400)
            copied = false
        }
    }

    LaunchedEffect(nodeId, workspace, path, reloadNonce) {
        loading = true
        error = null
        bitmap = null
        meta = null
        try {
            val res = fileApi.readFile(readFileRequest {
                this.workspace = workspace
                this.path = path
            }).getOrThrow()
            meta = res
            if (isImagePathOrMime(path, res.mimeType)) {
                val raw = hub.fetchRawFileBytes(nodeId, workspace, path)
                bitmap = withContext(Dispatchers.Default) { decodeSampledBitmap(raw, 2048) }
            }
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            error = reason(e)
        } finally {
            loading = false
        }
    }

    val isMd = path.endsWith(".md", true) || path.endsWith(".mdx", true)
    val extra = LocalExtra.current
    val cs = MaterialTheme.colorScheme

    Column(Modifier.fillMaxSize().padding(horizontal = 14.dp)) {
        // File preview action header
        Row(
            Modifier.fillMaxWidth().padding(bottom = 8.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            PillChip(
                label = tr("← Directory"),
                onClick = onBack,
                containerColor = extra.raised,
                borderColor = extra.ring,
            )
            Column(Modifier.weight(1f)) {
                Text(
                    path.substringAfterLast('/'),
                    style = MaterialTheme.typography.titleSmall,
                    color = cs.onBackground,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
                val info = buildList {
                    add(path)
                    meta?.file?.size?.takeIf { it > 0 }?.let { add(formatBytes(it)) }
                }.joinToString(" · ")
                Muted(info)
            }
            if (isMd && meta != null && !meta!!.binary) {
                PillChip(
                    label = if (renderMarkdown) tr("Source") else tr("Rendered"),
                    onClick = { renderMarkdown = !renderMarkdown },
                )
            } else if (meta != null && !meta!!.binary && bitmap == null) {
                PillChip(label = if (wrap) tr("Wrap") else tr("Scroll"), onClick = { wrap = !wrap })
            }
            if (meta != null && !meta!!.binary && meta!!.text.isNotEmpty()) {
                PillChip(
                    label = if (copied) tr("Copied") else tr("Copy"),
                    onClick = {
                        clipboard.setText(AnnotatedString(meta!!.text))
                        copied = true
                    },
                    textColor = if (copied) extra.success else cs.onSurface,
                )
            }
        }

        when {
            loading -> Box(Modifier.weight(1f).fillMaxWidth(), contentAlignment = Alignment.Center) {
                CircularProgressIndicator(Modifier.size(24.dp))
            }
            error != null -> Box(Modifier.weight(1f).fillMaxWidth().padding(24.dp), contentAlignment = Alignment.Center) {
                Text(tr("Couldn't read the file: {0}", error), color = cs.error)
            }
            bitmap != null -> {
                Column(
                    Modifier.weight(1f).fillMaxWidth().verticalScroll(rememberScrollState()),
                    horizontalAlignment = Alignment.CenterHorizontally,
                    verticalArrangement = Arrangement.spacedBy(10.dp),
                ) {
                    Box(
                        Modifier
                            .fillMaxWidth()
                            .raisedSurface(CardShape, lift = 4.dp)
                            .clickable { fullscreenImage = true }
                            .padding(8.dp),
                        contentAlignment = Alignment.Center,
                    ) {
                        Image(
                            bitmap = bitmap!!,
                            contentDescription = path,
                            contentScale = ContentScale.Fit,
                            modifier = Modifier
                                .fillMaxWidth()
                                .heightIn(min = 160.dp, max = 520.dp)
                                .clip(RoundedCornerShape(12.dp)),
                        )
                    }
                    Muted(tr("{0}×{1} · {2} · tap the image for full screen with pinch zoom", bitmap!!.width, bitmap!!.height, meta?.mimeType.orEmpty()))
                }
            }
            meta?.binary == true -> {
                Box(Modifier.weight(1f).fillMaxWidth().padding(24.dp), contentAlignment = Alignment.Center) {
                    SurfaceGroup {
                        Column(Modifier.padding(18.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                            Text(tr("Binary file"), style = MaterialTheme.typography.titleSmall, color = cs.onSurface)
                            Muted(tr("Type: {0}", meta!!.mimeType.ifBlank { "application/octet-stream" }))
                            Muted(tr("Size: {0}", formatBytes(meta!!.file.size)))
                        }
                    }
                }
            }
            meta != null -> {
                val content = meta!!.text
                Column(Modifier.weight(1f).fillMaxWidth().verticalScroll(rememberScrollState())) {
                    if (meta!!.truncated) {
                        Muted(tr("The file is over 1 MiB; previewing only the first 1 MiB."), Modifier.padding(bottom = 8.dp))
                    }
                    if (isMd && renderMarkdown) {
                        SurfaceGroup {
                            Box(Modifier.padding(14.dp)) {
                                StreamingMd(
                                    text = content,
                                    streaming = false,
                                    modifier = Modifier.fillMaxWidth(),
                                    hub = hub,
                                    nodeId = nodeId,
                                    workspace = workspace,
                                )
                            }
                        }
                    } else {
                        NumberedCodePreview(content = content, wrap = wrap)
                    }
                    Spacer(Modifier.height(16.dp))
                }
            }
        }
    }

    if (fullscreenImage && bitmap != null) {
        FullscreenImageDialog(
            title = path.substringAfterLast('/'),
            bitmap = bitmap!!,
            onDismiss = { fullscreenImage = false },
        )
    }
}

@Composable
private fun NumberedCodePreview(content: String, wrap: Boolean) {
    val cs = MaterialTheme.colorScheme
    val lines = remember(content) { content.lines().take(3_000) }
    val digits = lines.size.toString().length.coerceAtLeast(3)
    val shape = RoundedCornerShape(12.dp)
    val innerMod = if (wrap) Modifier.fillMaxWidth() else Modifier.fillMaxWidth().horizontalScroll(rememberScrollState())
    Column(
        Modifier
            .fillMaxWidth()
            .clip(shape)
            .border(1.dp, cs.outlineVariant, shape)
            .background(cs.surfaceContainer),
    ) {
        Column(innerMod.padding(vertical = 8.dp)) {
            lines.forEachIndexed { idx, line ->
                Row(Modifier.padding(horizontal = 10.dp, vertical = 0.5.dp), verticalAlignment = Alignment.Top) {
                    Text(
                        "${(idx + 1).toString().padStart(digits, ' ')}  ",
                        style = Mono,
                        color = cs.onSurfaceVariant.copy(alpha = 0.55f),
                    )
                    Text(line, style = Mono, color = cs.onSurface, softWrap = wrap)
                }
            }
        }
    }
}

@Composable
private fun SearchPillField(
    value: String,
    onValueChange: (String) -> Unit,
    placeholder: String,
) {
    Row(
        Modifier
            .fillMaxWidth()
            .height(40.dp)
            .raisedSurface(CircleShape, lift = 2.dp)
            .padding(horizontal = 14.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        Icon(Icons.Filled.Search, contentDescription = null, modifier = Modifier.size(16.dp), tint = MaterialTheme.colorScheme.onSurfaceVariant)
        BasicTextField(
            value = value,
            onValueChange = onValueChange,
            singleLine = true,
            textStyle = MaterialTheme.typography.bodyMedium.copy(color = MaterialTheme.colorScheme.onSurface),
            cursorBrush = SolidColor(MaterialTheme.colorScheme.primary),
            modifier = Modifier.weight(1f),
            decorationBox = { inner ->
                Box(contentAlignment = Alignment.CenterStart) {
                    if (value.isEmpty()) {
                        Text(placeholder, style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.onSurfaceVariant.copy(alpha = 0.7f))
                    }
                    inner()
                }
            },
        )
        if (value.isNotEmpty()) {
            Icon(
                Icons.Filled.Close,
                contentDescription = tr("Clear"),
                modifier = Modifier.size(16.dp).clickable { onValueChange("") },
                tint = MaterialTheme.colorScheme.onSurfaceVariant,
            )
        }
    }
}
