package io.github.kheesu.tether

import android.Manifest
import android.content.Intent
import android.graphics.Color
import android.os.Bundle
import androidx.activity.SystemBarStyle
import androidx.activity.compose.setContent
import androidx.activity.enableEdgeToEdge
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.isSystemInDarkTheme
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.ui.Modifier
import androidx.fragment.app.FragmentActivity
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import io.github.kheesu.tether.auth.Standing
import io.github.kheesu.tether.notify.ConnectionService
import io.github.kheesu.tether.ui.LocalClawd
import io.github.kheesu.tether.ui.LockedScreen
import io.github.kheesu.tether.ui.TetherTheme
import io.github.kheesu.tether.ui.SetupScreen
import io.github.kheesu.tether.ui.SignedInApp
import io.github.kheesu.tether.ui.resolveTheme

class MainActivity : FragmentActivity() {
    private val app get() = application as TetherApp
    private val askNotifications = registerForActivityResult(ActivityResultContracts.RequestPermission()) {}

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        app.activity = this
        opened(intent)
        setContent {
            val appearance by app.appearance.config.collectAsStateWithLifecycle()
            val systemDark = isSystemInDarkTheme()
            val dark = resolveTheme(appearance, systemDark).isDark
            LaunchedEffect(dark) {
                val style = SystemBarStyle.auto(Color.TRANSPARENT, Color.TRANSPARENT) { dark }
                enableEdgeToEdge(style, style)
            }
            TetherTheme(config = appearance, store = app.appearance) {
                CompositionLocalProvider(LocalClawd provides app.clawd) {
                    Surface(
                        modifier = Modifier.fillMaxSize(),
                        color = MaterialTheme.colorScheme.background,
                        contentColor = MaterialTheme.colorScheme.onBackground,
                    ) {
                        val standing by app.account.standing.collectAsStateWithLifecycle()
                        val store by app.store.collectAsStateWithLifecycle()
                        when (val s = standing) {
                            Standing.Unpaired -> SetupScreen(app.account)
                            is Standing.Locked -> LockedScreen(app.account, s.hubUrl)
                            is Standing.SignedIn -> store?.let { SignedInApp(app, s, it) }
                        }
                        if (standing is Standing.SignedIn) {
                            LaunchedEffect(Unit) {
                                askNotifications.launch(Manifest.permission.POST_NOTIFICATIONS)
                                startForegroundService(Intent(this@MainActivity, ConnectionService::class.java))
                            }
                        }
                    }
                }
            }
        }
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        opened(intent)
    }

    /** A notification's session to open, if the intent came from one. */
    private fun opened(intent: Intent) {
        val node = intent.getStringExtra(ConnectionService.EXTRA_NODE) ?: return
        app.opening.value = node to intent.getStringExtra(ConnectionService.EXTRA_SESSION)!!
    }

    override fun onStart() {
        super.onStart()
        app.foreground.value = true
    }

    override fun onStop() {
        app.foreground.value = false
        super.onStop()
    }

    override fun onDestroy() {
        if (app.activity === this) app.activity = null
        super.onDestroy()
    }
}
