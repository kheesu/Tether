package top.onemolchuan.code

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
import top.onemolchuan.code.auth.Account
import top.onemolchuan.code.auth.DeviceKey
import top.onemolchuan.code.auth.SecureStore
import top.onemolchuan.code.auth.Standing
import top.onemolchuan.code.state.SeenStore
import top.onemolchuan.code.state.Store
import top.onemolchuan.code.ui.AppearanceStore
import top.onemolchuan.code.ui.Sprite
import top.onemolchuan.code.ui.loadClawdAssets
import top.onemolchuan.code.update.AppUpdater

class TrizanoApp : Application() {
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
        Log.e("TrizanoApp", "Uncaught coroutine exception", throwable)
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
