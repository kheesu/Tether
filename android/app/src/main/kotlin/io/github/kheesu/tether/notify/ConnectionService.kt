package io.github.kheesu.tether.notify

import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.app.Service
import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.content.pm.ServiceInfo
import android.os.IBinder
import android.util.Log
import androidx.core.app.NotificationCompat
import androidx.core.app.NotificationManagerCompat
import com.connectrpc.getOrThrow
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Job
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.flow.collectLatest
import kotlinx.coroutines.launch
import tether.node.v1.Item
import tether.node.v1.PromptKind
import tether.node.v1.PromptOptionKind
import tether.node.v1.PromptState
import tether.node.v1.Session
import tether.node.v1.SessionState
import tether.node.v1.answerPromptRequest
import tether.node.v1.getSessionViewRequest
import io.github.kheesu.tether.MainActivity
import io.github.kheesu.tether.TetherApp
import io.github.kheesu.tether.R
import io.github.kheesu.tether.auth.Standing
import io.github.kheesu.tether.state.Store
import io.github.kheesu.tether.state.timelineKey
import io.github.kheesu.tether.tr

/**
 * Keeps the hub's event stream open while the phone is signed in, so a
 * session that waits for an answer or finishes reaches the person as a
 * notification even when the app is not on screen.
 */
class ConnectionService : Service() {
    private lateinit var app: TetherApp
    private var job: Job? = null

    override fun onBind(intent: Intent?): IBinder? = null

    override fun onCreate() {
        super.onCreate()
        app = application as TetherApp
        channels(this)
        val open = PendingIntent.getActivity(this, 0, Intent(this, MainActivity::class.java), PendingIntent.FLAG_IMMUTABLE)
        val ongoing = NotificationCompat.Builder(this, CHANNEL_CONNECTION)
            .setSmallIcon(R.drawable.ic_launcher_foreground)
            .setContentTitle(tr("Connected to the hub"))
            .setContentText(tr("You'll be alerted here when a session needs you"))
            .setContentIntent(open)
            .setOngoing(true)
            // Its own group, so the system does not bundle it with the reminders and hide their buttons.
            .setGroup(CHANNEL_CONNECTION)
            .build()
        startForeground(ONGOING_ID, ongoing, ServiceInfo.FOREGROUND_SERVICE_TYPE_DATA_SYNC)
        job = app.scope.launch {
            app.store.collectLatest { store ->
                if (store == null) return@collectLatest stopSelf()
                coroutineScope {
                    launch { store.sync(app.account::refused) }
                    launch { watch(store) }
                }
            }
        }
    }

    override fun onTimeout(startId: Int, fgsType: Int) {
        Log.w("ConnectionService", "Foreground service timeout (type=$fgsType); stopping cleanly")
        stopSelf(startId)
    }

    override fun onDestroy() {
        job?.cancel()
        super.onDestroy()
    }

    /** Notifies a session that starts waiting for an answer, and one whose turn ends, while the app is away. */
    private suspend fun watch(store: Store) {
        var held = emptyMap<String, Pair<String, Session>>()
        store.state.collect { state ->
            val now = state.nodes.flatMap { (nodeId, data) -> data.sessions.values.map { timelineKey(nodeId, it.name) to (nodeId to it) } }.toMap()
            for ((key, entry) in now) {
                val (nodeId, session) = entry
                val before = held[key]?.second
                val away = !app.foreground.value
                val delegated = session.hasParent() && session.parent.session.isNotEmpty()
                if (session.attention && before?.attention != true && away && !delegated) app.scope.launch { notifyPrompt(store, nodeId, session) }
                // An answer from anywhere, the app, a browser or the notification, takes the reminder away.
                if (!session.attention && before?.attention == true) NotificationManagerCompat.from(this).cancel(key.hashCode())
                if (before?.state == SessionState.SESSION_STATE_RUNNING && session.state != SessionState.SESSION_STATE_RUNNING && away) {
                    post(key, nodeId, session, CHANNEL_DONE, if (session.state == SessionState.SESSION_STATE_FAILED) tr("Something went wrong") else tr("Done"), session.error)
                }
            }
            held = now
        }
    }

    private suspend fun notifyPrompt(store: Store, nodeId: String, session: Session) {
        val hub = (app.account.standing.value as? Standing.SignedIn)?.hub ?: return
        val view = try {
            hub.node(nodeId).sessions.getSessionView(getSessionViewRequest { name = session.name }).getOrThrow()
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            Log.w("ConnectionService", "Failed to load prompt for $nodeId/${session.name}", e)
            return
        }
        val item = view.itemsList.lastOrNull { it.bodyCase == Item.BodyCase.PROMPT && it.prompt.state == PromptState.PROMPT_STATE_PENDING } ?: return
        val prompt = item.prompt
        val key = timelineKey(nodeId, session.name)
        val text = if (prompt.kind == PromptKind.PROMPT_KIND_QUESTION) prompt.questionsList.joinToString("\n") { it.question } else prompt.body.removePrefix("```sh\n").removeSuffix("\n```")
        // Questions are answered in the app; approvals right from the notification.
        val actions = if (prompt.questionsCount > 0) emptyList() else prompt.optionsList.filter {
            it.kind == PromptOptionKind.PROMPT_OPTION_KIND_ALLOW_ONCE || it.kind == PromptOptionKind.PROMPT_OPTION_KIND_DENY
        }.map { option ->
            val intent = Intent(this, PromptActionReceiver::class.java)
                .putExtra(EXTRA_NODE, nodeId).putExtra(EXTRA_SESSION, session.name).putExtra(EXTRA_ITEM, item.id).putExtra(EXTRA_OPTION, option.id)
            NotificationCompat.Action.Builder(0, option.label, PendingIntent.getBroadcast(this, (key + option.id).hashCode(), intent, PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT))
                // Allowing acts in the person's name, so it takes an unlocked phone; refusing does not.
                .setAuthenticationRequired(option.kind == PromptOptionKind.PROMPT_OPTION_KIND_ALLOW_ONCE)
                .build()
        }
        post(key, nodeId, session, CHANNEL_WAITING, prompt.title, text, actions)
    }

    private fun post(key: String, nodeId: String, session: Session, channel: String, title: String, text: String, actions: List<NotificationCompat.Action> = emptyList()) {
        val open = PendingIntent.getActivity(
            this, key.hashCode(),
            Intent(this, MainActivity::class.java).putExtra(EXTRA_NODE, nodeId).putExtra(EXTRA_SESSION, session.name).addFlags(Intent.FLAG_ACTIVITY_SINGLE_TOP),
            PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT,
        )
        val n = NotificationCompat.Builder(this, channel)
            .setSmallIcon(R.drawable.ic_launcher_foreground)
            .setContentTitle("${session.title} · $title")
            .setContentText(text)
            .setStyle(NotificationCompat.BigTextStyle().bigText(text))
            .setContentIntent(open)
            .setAutoCancel(true)
            .setCategory(if (channel == CHANNEL_WAITING) NotificationCompat.CATEGORY_REMINDER else NotificationCompat.CATEGORY_STATUS)
            .apply { actions.forEach(::addAction) }
            .build()
        if (NotificationManagerCompat.from(this).areNotificationsEnabled()) {
            @Suppress("MissingPermission")
            NotificationManagerCompat.from(this).notify(key.hashCode(), n)
        }
    }

    companion object {
        const val EXTRA_NODE = "node"
        const val EXTRA_SESSION = "session"
        const val EXTRA_ITEM = "item"
        const val EXTRA_OPTION = "option"
        private const val ONGOING_ID = 1
        private const val CHANNEL_CONNECTION = "connection"
        internal const val CHANNEL_WAITING = "waiting"
        private const val CHANNEL_DONE = "done"

        fun channels(context: Context) {
            val nm = context.getSystemService(NotificationManager::class.java)
            nm.createNotificationChannel(NotificationChannel(CHANNEL_WAITING, tr("Waiting for your decision"), NotificationManager.IMPORTANCE_HIGH).apply { description = tr("A session needs your approval or answer") })
            nm.createNotificationChannel(NotificationChannel(CHANNEL_DONE, tr("Done"), NotificationManager.IMPORTANCE_DEFAULT).apply { description = tr("A turn finished or failed") })
            nm.createNotificationChannel(NotificationChannel(CHANNEL_CONNECTION, tr("Stay connected"), NotificationManager.IMPORTANCE_MIN).apply { description = tr("Keeps the connection to the hub in the background") })
        }
    }
}

/** Answers a prompt from its notification's Allow or Deny. */
class PromptActionReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) {
        val app = context.applicationContext as TetherApp
        val hub = (app.account.standing.value as? Standing.SignedIn)?.hub ?: return
        val node = intent.getStringExtra(ConnectionService.EXTRA_NODE) ?: return
        val session = intent.getStringExtra(ConnectionService.EXTRA_SESSION) ?: return
        val itemId = intent.getStringExtra(ConnectionService.EXTRA_ITEM) ?: return
        val optionId = intent.getStringExtra(ConnectionService.EXTRA_OPTION) ?: return
        val pending = goAsync()
        app.scope.launch {
            try {
                hub.node(node).sessions.answerPrompt(answerPromptRequest {
                    this.session = session
                    item = itemId
                    option = optionId
                }).getOrThrow()
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                Log.w("PromptActionReceiver", "Failed to answer prompt $itemId on $node/$session", e)
                val key = timelineKey(node, session)
                val open = PendingIntent.getActivity(
                    context,
                    key.hashCode(),
                    Intent(context, MainActivity::class.java)
                        .putExtra(ConnectionService.EXTRA_NODE, node)
                        .putExtra(ConnectionService.EXTRA_SESSION, session)
                        .addFlags(Intent.FLAG_ACTIVITY_SINGLE_TOP),
                    PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT,
                )
                val failed = NotificationCompat.Builder(context, ConnectionService.CHANNEL_WAITING)
                    .setSmallIcon(R.drawable.ic_launcher_foreground)
                    .setContentTitle(tr("Can't answer the approval directly"))
                    .setContentText(e.message ?: tr("Tap to open the session"))
                    .setContentIntent(open)
                    .setAutoCancel(true)
                    .build()
                if (NotificationManagerCompat.from(context).areNotificationsEnabled()) {
                    @Suppress("MissingPermission")
                    NotificationManagerCompat.from(context).notify(key.hashCode(), failed)
                }
            } finally {
                pending.finish()
            }
        }
    }
}
