package io.github.kheesu.tether.state

import android.content.Context
import com.google.protobuf.Timestamp
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import tether.node.v1.Session
import tether.node.v1.SessionState
import java.util.Locale

/** Compact live duration matching web/src/lib/format.ts: "42s", "1m 05s", "2m 14s", "1h 02m". */
fun formatLiveDuration(totalSeconds: Long): String {
    val s = totalSeconds.coerceAtLeast(0L)
    val m = s / 60L
    val h = m / 60L
    return when {
        h > 0L -> String.format(Locale.US, "%dh %02dm", h, m % 60L)
        m > 0L -> String.format(Locale.US, "%dm %02ds", m, s % 60L)
        else -> "${s}s"
    }
}

/** Elapsed whole seconds since a running turn's start timestamp, or null when unset. */
fun elapsedTurnSeconds(turnStartTime: Timestamp, nowMs: Long): Long? {
    val startMs = timestampMs(turnStartTime)
    if (startMs <= 0L) return null
    return ((nowMs - startMs) / 1000L).coerceAtLeast(0L)
}

/** Highest-priority status for a collapsed machine or workspace header. */
enum class AggregateStatus {
    ATTENTION,
    WORKING,
    UNSEEN,
}

/** Picks the highest-priority status among sessions: ATTENTION > WORKING > UNSEEN. */
fun aggregateSessionStatus(
    sessions: List<Session>,
    isUnseen: (Session) -> Boolean,
): AggregateStatus? {
    var best: AggregateStatus? = null
    for (s in sessions) {
        if (s.attention) return AggregateStatus.ATTENTION
        if (s.state == SessionState.SESSION_STATE_RUNNING) {
            best = AggregateStatus.WORKING
        } else if (best == null && isUnseen(s)) {
            best = AggregateStatus.UNSEEN
        }
    }
    return best
}

/**
 * True when an idle session finished a turn after this device last opened it.
 * Sessions never opened on this device are not flagged.
 */
fun isUnseenCompletion(session: Session, seenRev: Long?): Boolean =
    session.state == SessionState.SESSION_STATE_IDLE && seenRev != null && session.rev > seenRev

/** Persists the last-viewed revision of each session on this device. */
class SeenStore(context: Context) {
    private val prefs = context.getSharedPreferences("tether_seen", Context.MODE_PRIVATE)
    private val _revs = MutableStateFlow(readAll())
    val revs: StateFlow<Map<String, Long>> = _revs.asStateFlow()

    private fun readAll(): Map<String, Long> = buildMap {
        for ((k, v) in prefs.all) {
            if (v is Long) put(k, v)
        }
    }

    fun markSeen(nodeId: String, sessionName: String, rev: Long) {
        val key = timelineKey(nodeId, sessionName)
        if (_revs.value[key] == rev) return
        prefs.edit().putLong(key, rev).apply()
        _revs.value = _revs.value + (key to rev)
    }
}
