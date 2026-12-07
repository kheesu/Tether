package io.github.kheesu.tether.net

import com.google.protobuf.ByteString
import tether.node.v1.DialResponse
import tether.node.v1.dialClose
import tether.node.v1.dialOpen
import tether.node.v1.dialRequest
import okhttp3.Response
import okhttp3.WebSocket
import okhttp3.WebSocketListener
import okio.ByteString.Companion.toByteString
import java.io.Closeable
import java.io.IOException
import java.io.OutputStream
import java.net.BindException
import java.net.InetAddress
import java.net.InetSocketAddress
import java.net.ServerSocket
import java.net.Socket
import java.util.Collections
import java.util.concurrent.ConcurrentHashMap
import java.util.concurrent.Executors
import java.util.concurrent.atomic.AtomicBoolean
import io.github.kheesu.tether.tr

/**
 * Maps remote node loopback ports to the same local 127.0.0.1:<port> over
 * hub-bridged PreviewService.Dial WebSocket tunnels with annotation injection.
 *
 * Each local port stays open until every preview screen holding a [Lease] for
 * it closes. If the port is already bound by another process or forwarded for
 * another node, [acquire] fails immediately instead of falling back to a random
 * port so host, origin and cookie semantics stay intact.
 */
class PreviewForwarder(
    private val dialSocket: (nodeId: String, listener: WebSocketListener) -> WebSocket,
) {
    constructor(hub: Hub) : this(hub::dialPreviewSocket)

    interface Lease : Closeable {
        val nodeId: String
        val remotePort: Int
        val localPort: Int
    }

    private class ActivePort(
        val nodeId: String,
        val remotePort: Int,
        val localPort: Int,
        val server: ServerSocket,
    ) {
        var refs: Int = 1
        val closed = AtomicBoolean(false)
        val sockets: MutableSet<Socket> = Collections.newSetFromMap(ConcurrentHashMap())

        fun shutdown() {
            if (!closed.compareAndSet(false, true)) return
            runCatching { server.close() }
            for (s in sockets) runCatching { s.close() }
            sockets.clear()
        }
    }

    private val lock = Any()
    private val active = HashMap<Int, ActivePort>()
    private val executor = Executors.newCachedThreadPool { r ->
        Thread(r, "preview-forward").apply { isDaemon = true }
    }

    /**
     * Starts (or shares) a 127.0.0.1:<localPort> listener tunneling to
     * [nodeId]'s 127.0.0.1:<remotePort>. Production callers omit [localPort]
     * so local and remote ports stay identical.
     */
    fun acquire(nodeId: String, remotePort: Int, localPort: Int = remotePort): Lease {
        require(remotePort in 1..65535) { tr("The port must be from 1 to 65535") }
        require(localPort in 1..65535) { tr("The port must be from 1 to 65535") }

        val entry: ActivePort
        var started = false
        synchronized(lock) {
            val existing = active[localPort]
            if (existing != null) {
                if (existing.nodeId == nodeId && existing.remotePort == remotePort) {
                    existing.refs++
                    entry = existing
                } else {
                    throw IOException(tr("Local port {0} is already in use", localPort))
                }
            } else {
                val server = try {
                    ServerSocket().apply {
                        reuseAddress = true
                        bind(InetSocketAddress(InetAddress.getByName("127.0.0.1"), localPort))
                    }
                } catch (e: BindException) {
                    throw IOException(tr("Local port {0} is already in use", localPort), e)
                }
                entry = ActivePort(nodeId, remotePort, localPort, server)
                active[localPort] = entry
                started = true
            }
        }

        if (started) {
            executor.execute { acceptLoop(entry) }
        }

        val released = AtomicBoolean(false)
        return object : Lease {
            override val nodeId: String get() = entry.nodeId
            override val remotePort: Int get() = entry.remotePort
            override val localPort: Int get() = entry.localPort

            override fun close() {
                if (!released.compareAndSet(false, true)) return
                val toStop = synchronized(lock) {
                    val cur = active[localPort] ?: return@synchronized null
                    if (cur !== entry) return@synchronized null
                    cur.refs--
                    if (cur.refs <= 0) {
                        active.remove(localPort)
                        cur
                    } else {
                        null
                    }
                }
                toStop?.shutdown()
            }
        }
    }

    /** Stops every active local listener and closes its connections. */
    fun closeAll() {
        val all = synchronized(lock) {
            val copy = active.values.toList()
            active.clear()
            copy
        }
        all.forEach { it.shutdown() }
    }

    private fun acceptLoop(entry: ActivePort) {
        while (!entry.closed.get()) {
            val socket = try {
                entry.server.accept()
            } catch (_: IOException) {
                break
            }
            if (entry.closed.get()) {
                runCatching { socket.close() }
                break
            }
            runCatching { socket.tcpNoDelay = true }
            entry.sockets.add(socket)
            relayConnection(entry, socket)
        }
    }

    private fun relayConnection(entry: ActivePort, socket: Socket) {
        val output = socket.getOutputStream()
        val done = AtomicBoolean(false)
        val wroteToSocket = AtomicBoolean(false)

        fun finish(ws: WebSocket?, closeWs: Boolean, errorMessage: String? = null) {
            if (!done.compareAndSet(false, true)) return
            entry.sockets.remove(socket)
            if (errorMessage != null && !entry.closed.get() && wroteToSocket.compareAndSet(false, true)) {
                writeErrorHttp(output, errorMessage)
                runCatching { socket.shutdownOutput() }
            }
            if (closeWs) ws?.close(1000, null)
            runCatching { socket.close() }
        }

        dialSocket(
            entry.nodeId,
            object : WebSocketListener() {
                override fun onOpen(webSocket: WebSocket, response: Response) {
                    if (entry.closed.get()) {
                        finish(webSocket, closeWs = true)
                        return
                    }
                    val openFrame = dialRequest {
                        open = dialOpen {
                            port = entry.remotePort
                            annotate = true
                        }
                    }.toByteArray().toByteString()
                    if (!webSocket.send(openFrame)) {
                        finish(webSocket, closeWs = false, errorMessage = tr("Couldn't set up the preview tunnel"))
                        return
                    }
                    executor.execute {
                        pumpTcpToWs(socket, webSocket) { closeWs -> finish(webSocket, closeWs) }
                    }
                }

                override fun onMessage(webSocket: WebSocket, bytes: okio.ByteString) {
                    val res = try {
                        DialResponse.parseFrom(bytes.toByteArray())
                    } catch (_: IOException) {
                        finish(webSocket, closeWs = true, errorMessage = tr("The preview tunnel returned data that couldn't be parsed"))
                        return
                    }
                    try {
                        when (res.kindCase) {
                            DialResponse.KindCase.DATA -> {
                                wroteToSocket.set(true)
                                output.write(res.data.toByteArray())
                                output.flush()
                            }
                            DialResponse.KindCase.CLOSE_WRITE -> {
                                socket.shutdownOutput()
                            }
                            else -> {}
                        }
                    } catch (_: IOException) {
                        finish(webSocket, closeWs = true)
                    }
                }

                override fun onClosing(webSocket: WebSocket, code: Int, reason: String) {
                    webSocket.close(1000, null)
                    val err = if (code != 1000) reason.ifBlank { tr("The preview tunnel closed unexpectedly ({0})", code) } else null
                    finish(webSocket, closeWs = false, errorMessage = err)
                }

                override fun onClosed(webSocket: WebSocket, code: Int, reason: String) {
                    val err = if (code != 1000) reason.ifBlank { tr("The preview tunnel closed unexpectedly ({0})", code) } else null
                    finish(webSocket, closeWs = false, errorMessage = err)
                }

                override fun onFailure(webSocket: WebSocket, t: Throwable, response: Response?) {
                    val err = t.message?.takeIf { it.isNotBlank() } ?: t.javaClass.simpleName
                    finish(webSocket, closeWs = false, errorMessage = err)
                }
            },
        )
    }

    private fun pumpTcpToWs(socket: Socket, ws: WebSocket, onAbort: (closeWs: Boolean) -> Unit) {
        val input = socket.getInputStream()
        val buf = ByteArray(32 * 1024)
        try {
            while (true) {
                val n = input.read(buf)
                if (n < 0) {
                    val closeFrame = dialRequest {
                        closeWrite = dialClose {}
                    }.toByteArray().toByteString()
                    ws.send(closeFrame)
                    return
                }
                if (n > 0) {
                    val frame = dialRequest {
                        data = ByteString.copyFrom(buf, 0, n)
                    }.toByteArray().toByteString()
                    if (!ws.send(frame)) {
                        onAbort(false)
                        return
                    }
                }
            }
        } catch (_: IOException) {
            onAbort(true)
        }
    }

    private fun writeErrorHttp(output: OutputStream, message: String) {
        val escaped = message
            .replace("&", "&amp;")
            .replace("<", "&lt;")
            .replace(">", "&gt;")
            .replace("\"", "&quot;")
        val body = (
            tr("<!doctype html><meta charset=\"utf-8\"><title>Preview connection failed</title>") +
                "<body style=\"font-family:system-ui,sans-serif;padding:24px;color:#334155\">" +
                tr("<h3 style=\"margin:0 0 8px;font-size:15px\">Can't connect to the preview service</h3>") +
                "<p style=\"margin:0;font-size:13px\">$escaped</p></body>"
            ).toByteArray(Charsets.UTF_8)
        val header = (
            "HTTP/1.1 502 Bad Gateway\r\n" +
                "Content-Type: text/html; charset=utf-8\r\n" +
                "Content-Length: ${body.size}\r\n" +
                "Connection: close\r\n\r\n"
            ).toByteArray(Charsets.UTF_8)
        runCatching {
            output.write(header)
            output.write(body)
            output.flush()
        }
    }
}
