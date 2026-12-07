package io.github.kheesu.tether

import com.google.protobuf.ByteString
import org.junit.Assert.assertEquals
import org.junit.Test
import io.github.kheesu.tether.net.EntryRef
import io.github.kheesu.tether.state.Attempt
import io.github.kheesu.tether.state.Failover
import io.github.kheesu.tether.state.Next
import io.github.kheesu.tether.state.next

class FailoverTest {
    private val a = entry("a")
    private val b = entry("b")
    private val c = entry("c")

    @Test
    fun switchesAfterTwoFailuresInARow() {
        val once = Failover().next(listOf(a, b), a, Attempt.UNREACHABLE) as Next.Use
        assertEquals(a, once.entry)
        val twice = once.failover.next(listOf(a, b), a, Attempt.UNREACHABLE) as Next.Use
        assertEquals(b, twice.entry)
    }

    @Test
    fun locksOnlyWhenEveryEntryReachedRefuses() {
        val entries = listOf(a, b, c)
        val refused = Failover().next(entries, a, Attempt.REFUSED) as Next.Use
        assertEquals(b, refused.entry)
        val mismatched = refused.failover.next(entries, b, Attempt.MISMATCH) as Next.Use
        assertEquals(c, mismatched.entry)
        val once = mismatched.failover.next(entries, c, Attempt.UNREACHABLE) as Next.Use
        assertEquals(Next.Lock, once.failover.next(entries, c, Attempt.UNREACHABLE))

        // None reached: round again.
        val down = Failover().next(listOf(a, b), a, Attempt.MISMATCH) as Next.Use
        val again = (down.failover.next(listOf(a, b), b, Attempt.UNREACHABLE) as Next.Use).failover.next(listOf(a, b), b, Attempt.UNREACHABLE)
        assertEquals(Next.Use(a, Failover()), again)
    }

    private fun entry(id: String) = EntryRef(id, id, "https://$id.example.com", ByteString.copyFromUtf8(id))
}
