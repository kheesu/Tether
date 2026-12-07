package io.github.kheesu.tether.state

import com.google.protobuf.ByteString
import io.github.kheesu.tether.net.EntryRef

/** How an attempt to sync through an entry failed. */
enum class Attempt {
    /** The entry could not be reached or did not serve the stream. */
    UNREACHABLE,

    /** The entry's Hello did not prove the key the phone knows it by. */
    MISMATCH,

    /** The entry refused the ticket. */
    REFUSED,
}

/**
 * The failed attempts since an entry last served the stream: how many in a
 * row on the entry in use, and the entries given up on, by key.
 */
data class Failover(
    val failures: Int = 0,
    val refused: Set<ByteString> = emptySet(),
    val unreachable: Set<ByteString> = emptySet(),
)

/** What the sync loop does after a failed attempt. */
sealed interface Next {
    /** Syncs through entry, standing at failover. */
    data class Use(val entry: EntryRef, val failover: Failover) : Next

    /** Every entry the phone reached refused the ticket. */
    data object Lock : Next
}

/** Failures in a row on an entry that make the phone try the next one. */
private const val SWITCH_AFTER = 2

/**
 * Picks the entry to sync through after attempt failed on current, among
 * entries in the order the phone tries them: current again until it fails
 * twice in a row, and the next one at once after a refusal or a wrong key.
 * It locks only once every entry it reached refused the ticket, as an entry
 * may not have synced the device's admission yet; when it reached none, it
 * goes round again.
 */
fun Failover.next(entries: List<EntryRef>, current: EntryRef, attempt: Attempt): Next {
    if (attempt == Attempt.UNREACHABLE && failures + 1 < SWITCH_AFTER) return Next.Use(current, copy(failures = failures + 1))
    val tally = when (attempt) {
        Attempt.REFUSED -> Failover(refused = refused.plusElement(current.key), unreachable = unreachable)
        else -> Failover(refused = refused, unreachable = unreachable.plusElement(current.key))
    }
    val from = entries.indexOfFirst { it.key == current.key }
    val after = List(entries.size) { entries[(from + 1 + it) % entries.size] }
    val left = after.firstOrNull { it.key !in tally.refused && it.key !in tally.unreachable }
    return when {
        left != null -> Next.Use(left, tally)
        tally.refused.isNotEmpty() -> Next.Lock
        else -> Next.Use(after.first(), Failover())
    }
}
