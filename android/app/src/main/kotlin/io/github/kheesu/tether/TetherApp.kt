package io.github.kheesu.tether

import android.app.Application
import android.util.Log
import androidx.fragment.app.FragmentActivity
import kotlinx.coroutines.CoroutineExceptionHandler
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.SharingStarted
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.map
import kotlinx.coroutines.flow.stateIn
import io.github.kheesu.tether.auth.Account
import io.github.kheesu.tether.auth.DeviceKey
import io.github.kheesu.tether.auth.SecureStore
import io.github.kheesu.tether.auth.Standing
import io.github.kheesu.tether.state.SeenStore
import io.github.kheesu.tether.state.Store
import io.github.kheesu.tether.ui.AppearanceStore
import io.github.kheesu.tether.ui.Sprite
import io.github.kheesu.tether.ui.loadClawdAssets
import io.github.kheesu.tether.update.AppUpdater

class TetherApp : Application() {
    override fun attachBaseContext(base: android.content.Context) {
        super.attachBaseContext(base)
        // Before anything shows text: tr() reads the language.
        L10n.load(base)
    }

    /** The activity on screen, which the fingerprint prompt needs. */
    var activity: FragmentActivity? = null

    /** Whether the person is looking at the app, so nothing needs a notification. */
    val foreground = MutableStateFlow(false)

    /** A session a notification asked to open, as node id and session name. */
    val opening = MutableStateFlow<Pair<String, String>?>(null)

    private val uncaughtHandler = CoroutineExceptionHandler { _, throwable ->
        Log.e("TetherApp", "Uncaught coroutine exception", throwable)
    }

    val scope = CoroutineScope(SupervisorJob() + Dispatchers.Main.immediate + uncaughtHandler)

    val appearance by lazy { AppearanceStore(this) }

    val updater by lazy { AppUpdater(this) }

    val seen by lazy { SeenStore(this) }

    /** Official Clawd sprite sheets bundled in assets/clawd/, decoded once per process. */
    val clawd: Map<String, Sprite> by lazy { loadClawdAssets(assets) }

    val account by lazy { Account(SecureStore(this), DeviceKey { activity }) }

    /**
     * The signed-in hub's state, one store per sign-in, shared by the screens
     * and the ConnectionService that keeps it in sync.
     */
    val store: StateFlow<Store?> by lazy {
        account.standing.map { (it as? Standing.SignedIn)?.let { s -> Store(s.hub) } }.stateIn(scope, SharingStarted.Eagerly, null)
    }
}
