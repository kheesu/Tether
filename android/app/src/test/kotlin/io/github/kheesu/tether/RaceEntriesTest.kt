package io.github.kheesu.tether

import com.google.protobuf.ByteString
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.delay
import kotlinx.coroutines.test.currentTime
import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import io.github.kheesu.tether.net.EntryRef
import io.github.kheesu.tether.net.raceEntries
import java.io.IOException

@OptIn(ExperimentalCoroutinesApi::class)
class RaceEntriesTest {
    private val a = entry("a")
    private val b = entry("b")

    @Test
    fun nextWinsWhenCurrentIsSlow() = runTest {
        var bStartedAt = -1L
        var aCancelled = false
        val winner = raceEntries(listOf(a, b), a) { e ->
            if (e == a) {
                try {
                    delay(1_000)
                } catch (c: CancellationException) {
                    aCancelled = true
                    throw c
                }
            } else {
                bStartedAt = currentTime
                delay(10)
            }
        }
        assertEquals(b, winner)
        assertEquals(250L, bStartedAt)
        assertTrue(aCancelled)
        assertEquals(260L, currentTime)
    }

    @Test
    fun nextStartsImmediatelyWhenCurrentFailsEarly() = runTest {
        var bStartedAt = -1L
        val winner = raceEntries(listOf(a, b), a) { e ->
            if (e == a) {
                throw IOException("a down")
            } else {
                bStartedAt = currentTime
                delay(10)
            }
        }
        assertEquals(b, winner)
        assertEquals(0L, bStartedAt)
        assertEquals(10L, currentTime)
    }

    @Test
    fun throwsCurrentErrorWhenBothFail() = runTest {
        val thrown = runCatching {
            raceEntries(listOf(a, b), a) { e ->
                if (e == a) throw IOException("a down") else throw IOException("b down")
            }
        }.exceptionOrNull()
        assertTrue(thrown is IOException)
        assertEquals("a down", thrown?.message)
    }

    private fun entry(id: String) = EntryRef(id, id, "https://$id.example.com", ByteString.copyFromUtf8(id))
}
