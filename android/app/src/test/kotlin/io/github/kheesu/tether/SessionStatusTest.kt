package io.github.kheesu.tether

import com.google.protobuf.Timestamp
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import io.github.kheesu.tether.state.AggregateStatus
import io.github.kheesu.tether.state.aggregateSessionStatus
import io.github.kheesu.tether.state.elapsedTurnSeconds
import io.github.kheesu.tether.state.formatLiveDuration
import io.github.kheesu.tether.state.isUnseenCompletion
import tether.node.v1.Session
import tether.node.v1.SessionState

class SessionStatusTest {
    private fun session(
        state: SessionState = SessionState.SESSION_STATE_IDLE,
        attention: Boolean = false,
        rev: Long = 1L,
    ): Session = Session.newBuilder()
        .setState(state)
        .setAttention(attention)
        .setRev(rev)
        .build()

    @Test
    fun formatLiveDurationMatchesWebConvention() {
        assertEquals("0s", formatLiveDuration(-5L))
        assertEquals("0s", formatLiveDuration(0L))
        assertEquals("42s", formatLiveDuration(42L))
        assertEquals("1m 05s", formatLiveDuration(65L))
        assertEquals("2m 14s", formatLiveDuration(134L))
        assertEquals("1h 02m", formatLiveDuration(3720L))
        assertEquals("1h 02m", formatLiveDuration(3779L))
    }

    @Test
    fun elapsedTurnSecondsHandlesUnsetAndClampsFutureClock() {
        assertNull(elapsedTurnSeconds(Timestamp.getDefaultInstance(), 10_000L))
        val start = Timestamp.newBuilder().setSeconds(100L).build()
        assertEquals(0L, elapsedTurnSeconds(start, 95_000L))
        assertEquals(42L, elapsedTurnSeconds(start, 142_500L))
    }

    @Test
    fun aggregateStatusPrioritizesAttentionThenWorkingThenUnseen() {
        val seenIdle = session(SessionState.SESSION_STATE_IDLE, rev = 2L)
        val unseenIdle = session(SessionState.SESSION_STATE_IDLE, rev = 5L)
        val running = session(SessionState.SESSION_STATE_RUNNING, rev = 3L)
        val waiting = session(SessionState.SESSION_STATE_RUNNING, attention = true, rev = 4L)
        val isUnseen: (Session) -> Boolean = { it.rev == 5L }

        assertNull(aggregateSessionStatus(emptyList(), isUnseen))
        assertNull(aggregateSessionStatus(listOf(seenIdle), isUnseen))
        assertEquals(AggregateStatus.UNSEEN, aggregateSessionStatus(listOf(seenIdle, unseenIdle), isUnseen))
        assertEquals(AggregateStatus.WORKING, aggregateSessionStatus(listOf(unseenIdle, running), isUnseen))
        assertEquals(AggregateStatus.ATTENTION, aggregateSessionStatus(listOf(unseenIdle, running, waiting), isUnseen))
    }

    @Test
    fun unseenCompletionRequiresPriorSeenRevAndIdleState() {
        val idle = session(SessionState.SESSION_STATE_IDLE, rev = 9L)
        val running = session(SessionState.SESSION_STATE_RUNNING, rev = 9L)

        assertFalse(isUnseenCompletion(idle, null))
        assertTrue(isUnseenCompletion(idle, 3L))
        assertFalse(isUnseenCompletion(idle, 9L))
        assertFalse(isUnseenCompletion(running, 3L))
    }
}
