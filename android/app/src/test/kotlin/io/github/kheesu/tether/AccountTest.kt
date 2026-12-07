package io.github.kheesu.tether

import com.google.protobuf.ByteString
import org.junit.Assert.assertEquals
import org.junit.Test
import io.github.kheesu.tether.auth.Account
import io.github.kheesu.tether.net.EntryRef
import java.util.Base64

class AccountTest {
    @Test
    fun theHubPairedWithBecomesTheOnlyEntry() {
        val key = SoftwareKey().publicKey()
        val settings = MemorySettings().apply {
            this["hub_url"] = "https://code.example.com"
            this["hub_key"] = Base64.getEncoder().encodeToString(key)
            this["device"] = "devices/phone"
            this["token"] = "token"
        }
        assertEquals(listOf(EntryRef("", "", "https://code.example.com", ByteString.copyFrom(key))), Account(settings, SoftwareKey()).list)
    }
}
