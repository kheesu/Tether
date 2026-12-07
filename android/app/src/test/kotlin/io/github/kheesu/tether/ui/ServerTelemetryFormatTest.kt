package io.github.kheesu.tether.ui

import org.junit.Assert.assertEquals
import org.junit.Test

class ServerTelemetryFormatTest {
    @Test
    fun formatsBinaryBytesAndRates() {
        assertEquals("0 B", formatTelemetryBytes(0L))
        assertEquals("512 B", formatTelemetryBytes(512L))
        assertEquals("562 MiB", formatTelemetryBytes(562L * 1024L * 1024L))
        assertEquals("4.3 GiB", formatTelemetryBytes((4.3 * 1024 * 1024 * 1024).toLong()))
        assertEquals("252 GiB", formatTelemetryBytes(252L * 1024L * 1024L * 1024L))

        assertEquals("0 B/s", formatTelemetryRate(0.0))
        assertEquals("88.2 KiB/s", formatTelemetryRate(88.2 * 1024.0))
        assertEquals("112 KiB/s", formatTelemetryRate(112.0 * 1024.0))
        assertEquals("1.5 MiB/s", formatTelemetryRate(1.5 * 1024.0 * 1024.0))
    }

    @Test
    fun formatsCompactUptimeAndPercent() {
        assertEquals("—", formatCompactUptime(0L))
        assertEquals("1m", formatCompactUptime(42L))
        assertEquals("2h 5m", formatCompactUptime(2L * 3600L + 5L * 60L))
        assertEquals("21d 22h 39m", formatCompactUptime(21L * 86400L + 22L * 3600L + 39L * 60L))
        assertEquals(55.0, telemetryPercent(55L, 100L), 1e-6)
        assertEquals(0.0, telemetryPercent(10L, 0L), 1e-6)
    }
}
