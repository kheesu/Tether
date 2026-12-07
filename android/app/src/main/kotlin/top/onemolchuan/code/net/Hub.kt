package top.onemolchuan.code.net

import com.connectrpc.ConnectException
import com.connectrpc.ProtocolClientConfig
import com.connectrpc.extensions.GoogleJavaLiteProtobufStrategy
import com.connectrpc.getOrThrow
import com.connectrpc.impl.ProtocolClient
import com.connectrpc.okhttp.ConnectOkHttpClient
import com.connectrpc.protocols.NetworkProtocol
import com.google.protobuf.ByteString
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.async
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.selects.onTimeout
import kotlinx.coroutines.selects.select
import kotlinx.coroutines.withContext
import trizano.hub.v1.AuthServiceClient
import trizano.hub.v1.DeviceServiceClient
import trizano.hub.v1.Entry
import trizano.hub.v1.EventServiceClient
import trizano.hub.v1.HelloResponse
import trizano.hub.v1.NodeServiceClient
import trizano.hub.v1.OrchestrationServiceClient
import trizano.hub.v1.UsageServiceClient
import trizano.hub.v1.helloRequest
import trizano.node.v1.AgentServiceClient
import trizano.node.v1.FileServiceClient
import trizano.node.v1.GitServiceClient
import trizano.node.v1.KnowledgeServiceClient
import trizano.node.v1.PortServiceClient
import trizano.node.v1.SessionServiceClient
import trizano.node.v1.SystemServiceClient
import trizano.node.v1.UsageServiceClient as NodeUsageServiceClient
import trizano.node.v1.WorkspaceServiceClient
import okhttp3.HttpUrl.Companion.toHttpUrl
import okhttp3.MediaType.Companion.toMediaTypeOrNull
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody.Companion.toRequestBody
import okhttp3.WebSocket
import okhttp3.WebSocketListener
import java.io.IOException
import java.security.GeneralSecurityException
import java.security.KeyFactory
import java.security.SecureRandom
import java.security.Signature
import java.security.spec.X509EncodedKeySpec
import java.util.Base64
import java.util.concurrent.ConcurrentHashMap
import java.util.concurrent.TimeUnit
import kotlin.math.abs
import top.onemolchuan.code.tr

/**
 * An entry of the roster the phone signs in through: where it is, and the
 * key its Hello proves. The id and title come with the entry's listing, so
 * they are empty for an entry the phone knows only from pairing.
 */
data class EntryRef(val id: String, val title: String, val origin: String, val key: ByteString)

/** The entries a Hub sends requests to and the ticket it sends with them; the account keeps them. */
interface Entries {
    /** Every entry, in the order the phone tries them. */
    val list: List<EntryRef>

    /** The entry requests go to. */
    val current: EntryRef

    /** Sends the requests from now on to entry, one of list. */
    fun use(entry: EntryRef)

    /** Takes the entries an entry listed (DeviceService.ListEntries) as the list. */
    fun listed(entries: List<Entry>)

    val token: String?

    /** An entry renewed the ticket sent as sent (decentralization-spec S10.4). */
    fun renewed(sent: String, token: String)
}

/** An entry's Hello did not prove the key the phone knows it by, or its clock is off. */
class EntryMismatch(message: String) : IOException(message)

/**
 * The hub API of the entry in use, and every node's under /nodes/{node}/, in
 * the protobuf encoding. Requests go to whichever entry entries says is in
 * use, so switching entries changes only where they go; they carry the
 * ticket once the entry has proved its key with Hello.
 */
class Hub(val entries: Entries) {
    /** Entries whose Hello proved their key since this Hub was made. */
    private val proven = mutableSetOf<ByteString>()

    private val unary = OkHttpClient.Builder()
        .addInterceptor { chain ->
            val entry = entries.current
            prove(entry)
            val origin = entry.origin.toHttpUrl()
            val token = entries.token
            val request = chain.request().newBuilder()
                .url(chain.request().url.newBuilder().scheme(origin.scheme).host(origin.host).port(origin.port).build())
            token?.let { request.header("Authorization", "Bearer $it") }
            val response = chain.proceed(request.build())
            response.header(RENEWED_TOKEN)?.let { entries.renewed(token!!, it) }
            response
        }
        // AwaitPairing holds a call for up to 25 seconds.
        .readTimeout(40, TimeUnit.SECONDS)
        .build()
    // The hub sends a heartbeat every 10 seconds, so a stream silent for 25 is dead.
    private val streaming = unary.newBuilder().readTimeout(25, TimeUnit.SECONDS).build()
    // WatchPorts only pushes on change without heartbeats, so it must not time out while idle.
    private val quietStreaming = unary.newBuilder().readTimeout(0, TimeUnit.MILLISECONDS).build()
    private val webSockets = unary.newBuilder()
        .readTimeout(0, TimeUnit.MILLISECONDS)
        .pingInterval(20, TimeUnit.SECONDS)
        .build()
    private val transfers = unary.newBuilder().writeTimeout(120, TimeUnit.SECONDS).readTimeout(120, TimeUnit.SECONDS).build()
    private val publicHttp = OkHttpClient.Builder().readTimeout(30, TimeUnit.SECONDS).build()
    private val http = ConnectOkHttpClient(unary, streaming)
    private val quietHttp = ConnectOkHttpClient(unary, quietStreaming)

    val previewForwarder = PreviewForwarder(this)

    /** The entry in use's address. */
    val baseUrl: String get() = entries.current.origin

    private val hub = protocol(http, baseUrl)
    val auth = AuthServiceClient(hub)
    val devices = DeviceServiceClient(hub)
    val nodes = NodeServiceClient(hub)
    val events = EventServiceClient(hub)
    val orchestration = OrchestrationServiceClient(hub)
    val usage = UsageServiceClient(hub)

    private val nodeClients = ConcurrentHashMap<String, NodeApi>()

    /** The API of the node with the id, the last segment of its name. */
    fun node(id: String): NodeApi = nodeClients.getOrPut(id) {
        val node = protocol(http, "$baseUrl/nodes/$id")
        val quietNode = protocol(quietHttp, "$baseUrl/nodes/$id")
        NodeApi(
            agents = AgentServiceClient(node),
            workspaces = WorkspaceServiceClient(node),
            sessions = SessionServiceClient(node),
            files = FileServiceClient(node),
            git = GitServiceClient(node),
            knowledge = KnowledgeServiceClient(node),
            ports = PortServiceClient(quietNode),
            system = SystemServiceClient(node),
            usage = NodeUsageServiceClient(node),
        )
    }

    /** Opens a PreviewService.Dial WebSocket tunnel to [nodeId] with the active entry's credentials. */
    fun dialPreviewSocket(nodeId: String, listener: WebSocketListener): WebSocket {
        val url = baseUrl.toHttpUrl().newBuilder()
            .addPathSegment("nodes")
            .addPathSegment(nodeId)
            .addPathSegment("trizano.node.v1.PreviewService")
            .addPathSegment("Dial")
            .build()
        return webSockets.newWebSocket(Request.Builder().url(url).build(), listener)
    }

    /**
     * Races the entry in use against the next one (decentralization-spec S11.3):
     * whoever proves its key with Hello first becomes current and is marked proven.
     */
    suspend fun race() {
        val list = entries.list
        if (list.size < 2) return
        val current = entries.current
        val winner = raceEntries(list, current) { hello(authAt(it.origin), it.key) }
        synchronized(proven) { proven.add(winner.key) }
        if (winner != current) entries.use(winner)
    }

    /**
     * Has the entry prove with Hello, the first time a request goes to it,
     * that it holds the key the phone knows it by: only then does it get the
     * ticket. Runs on OkHttp's threads, one Hello at a time.
     */
    private fun prove(entry: EntryRef) {
        synchronized(proven) {
            if (entry.key in proven) return
            try {
                runBlocking { hello(authAt(entry.origin), entry.key) }
            } catch (e: ConnectException) {
                // OkHttp fails a call cleanly only on an IOException.
                throw IOException(e.message, e)
            }
            proven.add(entry.key)
        }
    }

    /** Uploads a chat attachment to the node and returns its stored metadata. */
    suspend fun uploadAttachment(nodeId: String, name: String, mimeType: String?, bytes: ByteArray): UploadedAttachment =
        withContext(Dispatchers.IO) {
            val url = baseUrl.toHttpUrl().newBuilder()
                .addPathSegment("nodes")
                .addPathSegment(nodeId)
                .addPathSegment("attachments")
                .addQueryParameter("name", name)
                .build()
            val body = bytes.toRequestBody((mimeType ?: "application/octet-stream").toMediaTypeOrNull())
            val req = Request.Builder().url(url).post(body).build()
            transfers.newCall(req).execute().use { res ->
                val text = res.body?.string().orEmpty()
                if (!res.isSuccessful) throw IOException(text.trim().ifEmpty { "HTTP ${res.code}" })
                parseUploadedAttachment(text)
            }
        }

    /** Downloads a stored chat attachment's bytes from the node. */
    suspend fun fetchAttachmentBytes(nodeId: String, id: String): ByteArray =
        withContext(Dispatchers.IO) {
            val url = baseUrl.toHttpUrl().newBuilder()
                .addPathSegment("nodes")
                .addPathSegment(nodeId)
                .addPathSegment("attachments")
                .addPathSegment(id)
                .build()
            val req = Request.Builder().url(url).get().build()
            transfers.newCall(req).execute().use { res ->
                if (!res.isSuccessful) throw IOException("HTTP ${res.code}")
                res.body?.bytes() ?: ByteArray(0)
            }
        }

    /** Downloads raw bytes of a workspace file (images, media, downloads) from GET /nodes/{node}/raw. */
    suspend fun fetchRawFileBytes(nodeId: String, workspace: String, path: String): ByteArray =
        withContext(Dispatchers.IO) {
            val url = baseUrl.toHttpUrl().newBuilder()
                .addPathSegment("nodes")
                .addPathSegment(nodeId)
                .addPathSegment("raw")
                .addQueryParameter("workspace", workspace)
                .addQueryParameter("path", path)
                .build()
            val req = Request.Builder().url(url).get().build()
            transfers.newCall(req).execute().use { res ->
                if (!res.isSuccessful) throw IOException("HTTP ${res.code}")
                res.body?.bytes() ?: ByteArray(0)
            }
        }

    /** Downloads raw bytes of an outside-workspace media file from GET /nodes/{node}/media. */
    suspend fun fetchMediaFileBytes(nodeId: String, absPath: String): ByteArray =
        withContext(Dispatchers.IO) {
            val url = baseUrl.toHttpUrl().newBuilder()
                .addPathSegment("nodes")
                .addPathSegment(nodeId)
                .addPathSegment("media")
                .addQueryParameter("path", absPath)
                .build()
            val req = Request.Builder().url(url).get().build()
            transfers.newCall(req).execute().use { res ->
                if (!res.isSuccessful) throw IOException("HTTP ${res.code}")
                res.body?.bytes() ?: ByteArray(0)
            }
        }

    /**
     * Fetches image/media bytes by URL or hub-relative path. Sends the Hub Bearer token ONLY for
     * same-origin hub URLs so credentials never leak to external hosts.
     */
    suspend fun fetchUrlBytes(urlOrPath: String): ByteArray =
        withContext(Dispatchers.IO) {
            val trimmed = urlOrPath.trim()
            val isRelative = trimmed.startsWith("/")
            val resolved = if (isRelative) "${baseUrl.trimEnd('/')}$trimmed" else trimmed
            val sameOrigin = isRelative || resolved.startsWith(baseUrl.trimEnd('/') + "/")
            val client = if (sameOrigin) transfers else publicHttp
            val req = Request.Builder().url(resolved).get().build()
            client.newCall(req).execute().use { res ->
                if (!res.isSuccessful) throw IOException("HTTP ${res.code}")
                res.body?.bytes() ?: ByteArray(0)
            }
        }
}

/** The header an entry renews the ticket in. */
private const val RENEWED_TOKEN = "X-Trizano-Token"

private const val CLOCK_SKEW_MS = 5 * 60_000L
private const val HAPPY_EYEBALLS_DELAY_MS = 250L

/**
 * Races the current entry's Hello against the next entry in entries
 * (decentralization-spec S11.3): starts the next entry after 250 ms or as soon
 * as current fails, returns the first to pass while cancelling the other, and
 * throws current's error when both fail.
 */
@OptIn(ExperimentalCoroutinesApi::class)
suspend fun raceEntries(
    entries: List<EntryRef>,
    current: EntryRef,
    hello: suspend (EntryRef) -> Unit,
): EntryRef = coroutineScope {
    val next = entries[(entries.indexOfFirst { it.key == current.key } + 1) % entries.size]
    val first = async { probe(current, hello) }
    val early = select<Result<Unit>?> {
        first.onAwait { it }
        onTimeout(HAPPY_EYEBALLS_DELAY_MS) { null }
    }
    if (early != null && early.isSuccess) return@coroutineScope current

    val second = async { probe(next, hello) }
    if (early != null) {
        if (second.await().isSuccess) return@coroutineScope next
        throw early.exceptionOrNull()!!
    }

    val (firstSettled, outcome) = select {
        first.onAwait { true to it }
        second.onAwait { false to it }
    }
    if (outcome.isSuccess) {
        (if (firstSettled) second else first).cancel()
        return@coroutineScope if (firstSettled) current else next
    }
    val other = (if (firstSettled) second else first).await()
    if (other.isSuccess) return@coroutineScope if (firstSettled) next else current
    throw (if (firstSettled) outcome else other).exceptionOrNull()!!
}

private suspend fun probe(entry: EntryRef, hello: suspend (EntryRef) -> Unit): Result<Unit> =
    try {
        hello(entry)
        Result.success(Unit)
    } catch (e: CancellationException) {
        throw e
    } catch (e: Exception) {
        Result.failure(e)
    }

/** Calls that carry no ticket: Hello, pairing and signing in. AwaitPairing holds one for up to 25 seconds. */
private val unsigned = ConnectOkHttpClient(OkHttpClient.Builder().readTimeout(40, TimeUnit.SECONDS).build())

private fun protocol(http: ConnectOkHttpClient, base: String) = ProtocolClient(
    http,
    ProtocolClientConfig(
        host = base,
        serializationStrategy = GoogleJavaLiteProtobufStrategy(),
        networkProtocol = NetworkProtocol.CONNECT,
        // No deadline per call: the event stream lasts as long as the app
        // is open, and the read timeouts catch a dead connection.
        timeoutOracle = { null },
    ),
)

/** The AuthService at origin, for Hello, pairing and signing in. */
fun authAt(origin: String) = AuthServiceClient(protocol(unsigned, origin))

/**
 * Has the entry sign a fresh nonce, and checks that it holds key, if given:
 * the address may change, the entry may not; that the signature is good;
 * and that its clock is within five minutes of the phone's.
 */
suspend fun hello(auth: AuthServiceClient, key: ByteString?): HelloResponse {
    val nonce = ByteArray(32).also { SecureRandom().nextBytes(it) }
    val res = auth.hello(helloRequest { this.nonce = ByteString.copyFrom(nonce) }).getOrThrow()
    if (key != null && key != res.publicKey) throw EntryMismatch(tr("The entry at this address isn't the one the phone remembers"))
    val signed = try {
        Signature.getInstance("SHA256withECDSA").run {
            initVerify(KeyFactory.getInstance("EC").generatePublic(X509EncodedKeySpec(res.publicKey.toByteArray())))
            update("trizano-hello-v1\n${Base64.getUrlEncoder().withoutPadding().encodeToString(nonce)}\n${res.timestamp}".toByteArray())
            verify(res.signature.toByteArray())
        }
    } catch (e: GeneralSecurityException) {
        false
    }
    if (!signed) throw EntryMismatch(tr("The entry's identity signature is wrong"))
    if (abs(System.currentTimeMillis() - res.timestamp) > CLOCK_SKEW_MS) throw EntryMismatch(tr("The entry's clock is more than 5 minutes off from the phone's"))
    return res
}

data class UploadedAttachment(
    val id: String,
    val name: String,
    val mimeType: String,
    val size: Long,
)

class NodeApi(
    val agents: AgentServiceClient,
    val workspaces: WorkspaceServiceClient,
    val sessions: SessionServiceClient,
    val files: FileServiceClient,
    val git: GitServiceClient,
    val knowledge: KnowledgeServiceClient,
    val ports: PortServiceClient,
    val system: SystemServiceClient,
    val usage: NodeUsageServiceClient,
)

private fun parseUploadedAttachment(json: String): UploadedAttachment {
    val fields = parseFlatJsonObject(json)
    return UploadedAttachment(
        id = fields["id"] ?: throw IOException(tr("The server's attachment info has no id")),
        name = fields["name"] ?: "file",
        mimeType = fields["mimeType"] ?: "application/octet-stream",
        size = fields["size"]?.toLongOrNull() ?: 0L,
    )
}

/** Parses a flat JSON object into stringified key/value pairs without Android stub dependencies. */
private fun parseFlatJsonObject(s: String): Map<String, String> {
    var i = 0
    fun skipWs() {
        while (i < s.length && s[i].isWhitespace()) i++
    }
    fun readString(): String {
        if (i >= s.length || s[i] != '"') throw IOException(tr("Invalid JSON string"))
        i++
        val sb = StringBuilder()
        while (i < s.length) {
            val c = s[i++]
            if (c == '"') return sb.toString()
            if (c != '\\') {
                sb.append(c)
                continue
            }
            if (i >= s.length) throw IOException(tr("Unterminated JSON escape"))
            when (val esc = s[i++]) {
                '"', '\\', '/' -> sb.append(esc)
                'b' -> sb.append('\b')
                'f' -> sb.append('\u000C')
                'n' -> sb.append('\n')
                'r' -> sb.append('\r')
                't' -> sb.append('\t')
                'u' -> {
                    if (i + 4 > s.length) throw IOException(tr("Invalid Unicode escape"))
                    sb.append(s.substring(i, i + 4).toInt(16).toChar())
                    i += 4
                }
                else -> sb.append(esc)
            }
        }
        throw IOException(tr("Unterminated JSON string"))
    }

    val out = LinkedHashMap<String, String>()
    skipWs()
    if (i >= s.length || s[i++] != '{') throw IOException(tr("Invalid JSON object"))
    while (i < s.length) {
        skipWs()
        if (i < s.length && s[i] == '}') break
        val key = readString()
        skipWs()
        if (i >= s.length || s[i++] != ':') throw IOException(tr("Invalid JSON key"))
        skipWs()
        val value = if (i < s.length && s[i] == '"') {
            readString()
        } else {
            val start = i
            while (i < s.length && s[i] != ',' && s[i] != '}') i++
            s.substring(start, i).trim()
        }
        out[key] = value
        skipWs()
        if (i < s.length && s[i] == ',') i++
    }
    return out
}
