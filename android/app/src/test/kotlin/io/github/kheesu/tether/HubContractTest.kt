package io.github.kheesu.tether

import com.connectrpc.getOrThrow
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.launch
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withTimeout
import okhttp3.OkHttpClient
import okhttp3.Request
import java.io.IOException
import java.net.InetAddress
import java.net.InetSocketAddress
import kotlin.concurrent.thread
import tether.hub.v1.NodeState
import tether.hub.v1.getUsageSummaryRequest
import tether.hub.v1.handoffSessionRequest
import tether.hub.v1.listEntriesRequest
import tether.hub.v1.listNodesRequest
import tether.node.v1.Item
import tether.node.v1.PromptState
import tether.node.v1.SessionState
import tether.node.v1.TaskKind
import tether.node.v1.TaskState
import tether.node.v1.answerPromptRequest
import tether.node.v1.createSessionRequest
import tether.node.v1.createWorkspaceRequest
import tether.node.v1.getTaskOutputRequest
import tether.node.v1.questionAnswer
import tether.node.v1.sendMessageRequest
import tether.node.v1.stopTaskRequest
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Test
import io.github.kheesu.tether.auth.Account
import io.github.kheesu.tether.auth.Settings
import io.github.kheesu.tether.auth.Signer
import io.github.kheesu.tether.auth.Standing
import io.github.kheesu.tether.net.EntryRef
import io.github.kheesu.tether.state.Store
import io.github.kheesu.tether.state.Stream
import io.github.kheesu.tether.state.timelineKey
import java.io.File
import java.net.ServerSocket
import java.net.Socket
import java.nio.file.Files
import java.security.KeyPairGenerator
import java.security.Signature
import java.security.spec.ECGenParameterSpec

/**
 * Drives a real hub, built by `make build`, the way the app does: pairs a
 * device key approved from the hub's command line, syncs and saves the
 * entries the hub lists, runs a session on the local node with a fake claude
 * CLI, answers its questions, signs in again and is cut off when revoked.
 */
class HubContractTest {
    private val repo = File("../..").canonicalFile
    private val work = Files.createTempDirectory("tether-android").toFile()
    private val port = ServerSocket(0).use { it.localPort }
    // An origin: WebAuthn takes no IP address.
    private val url = "http://localhost:$port"
    private lateinit var hub: Process

    @Before
    fun startHub() {
        val fake = File(work, "fake").apply { mkdirs() }
        run(File(repo, "server"), "/usr/local/go/bin/go", "build", "-o", File(fake, "claude").path, "./hub/testdata/fakeclaude")
        hub = launchHub()
    }

    /** Starts the hub on the test's data and node, and waits until it listens. */
    private fun launchHub(): Process {
        val fake = File(work, "fake")
        val hub = ProcessBuilder(
            File(repo, "bin/tether-hub").path, "--listen", "127.0.0.1:$port", "--origin", url, "--data", File(work, "hub").path,
            "--node-bin", File(repo, "bin/tether-node").path, "--node-root", File(work, "node").path,
        ).apply {
            environment()["PATH"] = "${fake.path}:${System.getenv("PATH")}"
            environment()["SHELL"] = "/bin/sh"
            redirectErrorStream(true)
            redirectOutput(ProcessBuilder.Redirect.appendTo(File(work, "hub.log")))
        }.start()
        repeat(100) {
            if (runCatching { Socket("127.0.0.1", port).close() }.isSuccess) return hub
            Thread.sleep(100)
        }
        error("hub did not start:\n${File(work, "hub.log").readText()}")
    }

    @After
    fun stopHub() {
        hub.destroy()
        hub.waitFor()
        // The node daemon outlives the hub, as it does on a real machine.
        File(work, "node/run/node.lock").takeIf { it.exists() }?.readLines()?.firstOrNull()?.let { ProcessBuilder("kill", it.trim()).start().waitFor() }
        work.deleteRecursively()
    }

    @Test
    fun pairSyncRunSignInAgainAndRevoke() = runBlocking {
        withTimeout(60_000) {
            val account = Account(MemorySettings(), SoftwareKey())
            var code = ""
            account.pair(url, "JVM test", onCode = { code = it }, onProven = { tether("approve", code) })
            val signedIn = account.standing.value as Standing.SignedIn
            assertTrue(tether("devices").contains("JVM test"))

            val store = Store(signedIn.hub)
            val sync = launch { store.sync(account::refused) }
            val local = store.state.first { s ->
                s.stream == Stream.LIVE && s.nodes.values.any { it.node.entryHost && it.node.state == NodeState.NODE_STATE_ONLINE }
            }.nodes.entries.first { it.value.node.entryHost }.key
            // Connecting, the store saved the entries the entry lists in place of the one paired with.
            val listed = signedIn.hub.devices.listEntries(listEntriesRequest {}).getOrThrow().entriesList.single()
            assertEquals(listOf(EntryRef(listed.name.removePrefix("entries/"), listed.title, url, listed.publicKey)), account.list)

            val api = signedIn.hub.node(local)
            val workspace = api.workspaces.createWorkspace(createWorkspaceRequest { path = File(work, "ws").apply { mkdirs() }.path }).getOrThrow().workspace
            val session = api.sessions.createSession(createSessionRequest {
                this.workspace = workspace.name
                agent = "claude"
                text = "please run it"
            }).getOrThrow().session
            store.loadTimeline(local, session.name)
            val key = timelineKey(local, session.name)
            val prompt = store.state.first { s ->
                s.timelines[key]?.items.orEmpty().any { it.bodyCase == Item.BodyCase.PROMPT && it.prompt.state == PromptState.PROMPT_STATE_PENDING }
            }.timelines[key]!!.items.first { it.bodyCase == Item.BodyCase.PROMPT }
            api.sessions.answerPrompt(answerPromptRequest {
                this.session = session.name
                item = prompt.id
                option = "allow"
            }).getOrThrow()
            val done = store.state.first { s ->
                s.nodes[local]?.sessions?.get(session.name)?.state == SessionState.SESSION_STATE_IDLE &&
                    s.timelines[key]?.items.orEmpty().any { it.bodyCase == Item.BodyCase.TEXT && it.text.text == "echo: please run it" && !it.text.streaming }
            }
            assertEquals("please run it", done.timelines[key]!!.items.first { it.bodyCase == Item.BodyCase.USER }.user.text)

            // The hub restarts around a turn: the store reconnects with its cursors, and the node,
            // which kept running, has the turn's events for it.
            api.sessions.sendMessage(sendMessageRequest {
                this.session = session.name
                text = "meanwhile"
            }).getOrThrow()
            hub.destroy()
            hub.waitFor()
            store.state.first { it.stream == Stream.RECONNECTING }
            hub = launchHub()
            store.state.first { s ->
                s.stream == Stream.LIVE &&
                    s.timelines[key]?.items.orEmpty().any { it.bodyCase == Item.BodyCase.TEXT && it.text.text == "echo: meanwhile" && !it.text.streaming }
            }

            // Upload an image attachment, fetch it back, and send it in the session.
            val png = java.util.Base64.getDecoder().decode(
                "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+X2dIAAAAASUVORK5CYII=",
            )
            val uploaded = signedIn.hub.uploadAttachment(local, "dot.png", "image/png", png)
            assertTrue(uploaded.id.isNotBlank())
            assertEquals("dot.png", uploaded.name)
            assertEquals("image/png", uploaded.mimeType)
            assertEquals(png.size.toLong(), uploaded.size)
            assertTrue(signedIn.hub.fetchAttachmentBytes(local, uploaded.id).contentEquals(png))
            api.sessions.sendMessage(sendMessageRequest {
                this.session = session.name
                text = "see attached"
                attachments += uploaded.id
            }).getOrThrow()
            val withAttachment = store.state.first { s ->
                s.timelines[key]?.items.orEmpty().any {
                    it.bodyCase == Item.BodyCase.USER && it.user.attachmentsCount == 1
                }
            }.timelines[key]!!.items.first { it.bodyCase == Item.BodyCase.USER && it.user.attachmentsCount == 1 }
            assertEquals(uploaded.id, withAttachment.user.attachmentsList.first().id)
            assertEquals("dot.png", withAttachment.user.attachmentsList.first().name)
            assertEquals("image/png", withAttachment.user.attachmentsList.first().mimeType)
            store.state.first { s ->
                s.nodes[local]?.sessions?.get(session.name)?.state == SessionState.SESSION_STATE_IDLE &&
                    s.timelines[key]?.items.orEmpty().any { it.bodyCase == Item.BodyCase.TEXT && it.text.text == "echo: [image]\nsee attached" && !it.text.streaming }
            }

            // Claude's questions, answered from the app.
            val asked = api.sessions.createSession(createSessionRequest {
                this.workspace = workspace.name
                agent = "claude"
                text = "ask me"
            }).getOrThrow().session
            store.loadTimeline(local, asked.name)
            val askedKey = timelineKey(local, asked.name)
            val question = store.state.first { s ->
                s.timelines[askedKey]?.items.orEmpty().any { it.bodyCase == Item.BodyCase.PROMPT && it.prompt.questionsCount == 2 }
            }.timelines[askedKey]!!.items.first { it.bodyCase == Item.BodyCase.PROMPT }
            api.sessions.answerPrompt(answerPromptRequest {
                this.session = asked.name
                item = question.id
                option = "allow"
                answers += listOf(listOf("Red"), listOf("M", "L")).map { questionAnswer { answer += it } }
            }).getOrThrow()
            store.state.first { s ->
                s.timelines[askedKey]?.items.orEmpty().any { it.text.text == """answers: {"Which color?":"Red","Which sizes?":"M, L"}""" }
            }

            // Background shell task + subagent task sync via TaskChanged, GetTaskOutput, StopTask, and resync ListTasks.
            val tasked = api.sessions.createSession(createSessionRequest {
                this.workspace = workspace.name
                agent = "claude"
                text = "bg with an agent"
            }).getOrThrow().session
            val bgName = "${tasked.name}/tasks/b1"
            val agentName = "${tasked.name}/tasks/a1"
            val withTasks = store.state.first { s ->
                val t = s.nodes[local]?.tasks.orEmpty()
                t[bgName]?.state == TaskState.TASK_STATE_RUNNING &&
                    t[agentName]?.state == TaskState.TASK_STATE_COMPLETED
            }
            val bgTask = withTasks.nodes[local]!!.tasks.getValue(bgName)
            val agentTask = withTasks.nodes[local]!!.tasks.getValue(agentName)
            assertEquals(TaskKind.TASK_KIND_SHELL, bgTask.kind)
            assertTrue(bgTask.background)
            assertEquals(TaskKind.TASK_KIND_AGENT, agentTask.kind)
            assertEquals(7, agentTask.toolUses)
            assertEquals(9500L, agentTask.tokens)

            val taskOut = api.sessions.getTaskOutput(getTaskOutputRequest { name = bgName }).getOrThrow()
            assertTrue(taskOut.text.contains("ready"))
            api.sessions.stopTask(stopTaskRequest { name = bgName }).getOrThrow()
            store.state.first { s ->
                s.nodes[local]?.tasks?.get(bgName)?.state == TaskState.TASK_STATE_STOPPED
            }

            // Context Handoff and Hub Usage aggregation work end-to-end from Android.
            val handed = signedIn.hub.orchestration.handoffSession(handoffSessionRequest {
                sourceNode = local
                sourceSession = session.name
                targetNode = local
                targetAgent = "claude"
            }).getOrThrow()
            assertEquals(local, handed.targetNode)
            assertEquals(session.name, handed.session.handoff.sourceSession)
            assertTrue(handed.session.handoff.preview.contains("<handoff_context>"))

            val usage = signedIn.hub.usage.getUsageSummary(getUsageSummaryRequest {}).getOrThrow()
            assertTrue(usage.totalTurns >= 2L)
            assertTrue(usage.byAgentList.any { it.key == "claude" })

            // PreviewForwarder tunnels a node HTML server and injects /__tether/annotate.js.
            val devHtml = "<!doctype html><html><head><title>Dev App</title></head><body><button id=\"go\">Go</button></body></html>"
            val devBytes = devHtml.toByteArray(Charsets.UTF_8)
            val devServer = ServerSocket().apply {
                reuseAddress = true
                bind(InetSocketAddress(InetAddress.getByName("127.0.0.1"), 0))
            }
            val devThread = thread(isDaemon = true) {
                while (!devServer.isClosed) {
                    val sock = try {
                        devServer.accept()
                    } catch (_: IOException) {
                        break
                    }
                    sock.use { s ->
                        val reader = s.getInputStream().bufferedReader()
                        while (true) {
                            val line = reader.readLine() ?: break
                            if (line.isEmpty()) break
                        }
                        val resp = "HTTP/1.1 200 OK\r\nContent-Type: text/html; charset=utf-8\r\nContent-Length: ${devBytes.size}\r\nConnection: close\r\n\r\n"
                        s.getOutputStream().write(resp.toByteArray(Charsets.UTF_8))
                        s.getOutputStream().write(devBytes)
                        s.getOutputStream().flush()
                    }
                }
            }
            try {
                val devPort = devServer.localPort
                // Same-port bind fails with the localized conflict message when occupied locally.
                val conflict = runCatching { signedIn.hub.previewForwarder.acquire(local, devPort) }.exceptionOrNull()
                assertTrue(conflict is IOException && conflict.message!!.contains("本机端口 $devPort 已被占用"))

                // On a single test host, bind a free local port while dialing the node's devPort.
                val localPort = ServerSocket(0).use { it.localPort }
                signedIn.hub.previewForwarder.acquire(local, devPort, localPort).use {
                    val client = OkHttpClient()
                    val html = client.newCall(Request.Builder().url("http://127.0.0.1:$localPort/").build()).execute().use { res ->
                        assertEquals(200, res.code)
                        res.body!!.string()
                    }
                    assertTrue(
                        "Expected injected annotate.js script tag, got: $html",
                        html.contains("""<script src="/__tether/annotate.js"></script>"""),
                    )
                    val script = client.newCall(Request.Builder().url("http://127.0.0.1:$localPort/__tether/annotate.js").build()).execute().use { res ->
                        assertEquals(200, res.code)
                        res.body!!.string()
                    }
                    assertTrue(script.contains("__tetherAnnotate"))
                }
            } finally {
                devServer.close()
                devThread.join(2_000)
            }

            account.logout()
            assertTrue(account.standing.value is Standing.Locked)
            account.login()
            val again = account.standing.value as Standing.SignedIn
            assertEquals(1, again.hub.nodes.listNodes(listNodesRequest {}).getOrThrow().nodesList.size)

            // The old store's token is gone; a fresh one syncs, and stops for good once the device is revoked.
            sync.cancel()
            val fresh = Store(again.hub)
            val resync = launch { fresh.sync(account::refused) }
            fresh.state.first { it.stream == Stream.LIVE && it.nodes[local]?.tasks?.containsKey(agentName) == true }
            tether("revoke", again.device.removePrefix("devices/"))
            resync.join()
            assertTrue(account.standing.value is Standing.Locked)
        }
    }

    private fun tether(vararg args: String): String {
        val cmd = args.first()
        return run(repo, File(repo, "bin/tether-hub").path, cmd, "--data", File(work, "hub").path, *args.drop(1).toTypedArray())
    }

    private fun run(dir: File, vararg cmd: String): String {
        val p = ProcessBuilder(*cmd).directory(dir).redirectErrorStream(true).start()
        val out = p.inputStream.bufferedReader().readText()
        check(p.waitFor() == 0) { "${cmd.joinToString(" ")}: $out" }
        return out
    }
}

class MemorySettings : Settings {
    private val values = mutableMapOf<String, String>()
    override fun get(name: String) = values[name]
    override fun set(name: String, value: String?) {
        if (value == null) values.remove(name) else values[name] = value
    }
}

/** A device key in memory, standing in for the Keystore's. */
class SoftwareKey : Signer {
    private val pair = KeyPairGenerator.getInstance("EC").apply { initialize(ECGenParameterSpec("secp256r1")) }.generateKeyPair()
    override fun publicKey(): ByteArray = pair.public.encoded
    override suspend fun sign(message: ByteArray, reason: String): ByteArray =
        Signature.getInstance("SHA256withECDSA").apply {
            initSign(pair.private)
            update(message)
        }.sign()

    override fun delete() {}
}
