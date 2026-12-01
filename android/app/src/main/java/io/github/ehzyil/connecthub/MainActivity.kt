package io.github.ehzyil.connecthub

import android.Manifest
import android.content.Intent
import android.net.VpnService
import android.os.Build
import android.os.Bundle
import androidx.activity.ComponentActivity
import androidx.activity.compose.setContent
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.runtime.SideEffect
import androidx.core.view.WindowCompat
import io.github.ehzyil.connecthub.core.ProbeStatus
import io.github.ehzyil.connecthub.core.CoreStatus
import io.github.ehzyil.connecthub.ui.HubScreen
import io.github.ehzyil.connecthub.ui.HubTheme
import io.github.ehzyil.connecthub.ui.AppearanceStore
import io.github.ehzyil.connecthub.vpn.HubVpnService

class MainActivity : ComponentActivity() {
    private var requestedAction = HubVpnService.START_CORE
    private val permission = registerForActivityResult(ActivityResultContracts.StartActivityForResult()) {
        if (it.resultCode == RESULT_OK) startDebugService()
        else {
            CoreStatus.preparationFailure("vpn_permission_required")
            ProbeStatus.publish(false, "未取得系统 VPN 授权")
        }
    }
    private val notificationPermission = registerForActivityResult(ActivityResultContracts.RequestPermission()) { }

    override fun onStart() { super.onStart(); CoreStatus.accessVisibility(true) }
    override fun onStop() { CoreStatus.accessVisibility(false); super.onStop() }

    override fun onCreate(savedInstanceState: Bundle?) {
        val appearance = AppearanceStore(this)
        setTheme(if (appearance.darkTheme()) R.style.Theme_ConnectHub else R.style.Theme_ConnectHub_Light)
        super.onCreate(savedInstanceState)
        requestedAction = savedInstanceState?.getString("requestedAction") ?: HubVpnService.START_CORE
        setContent {
            val state by ProbeStatus.state.collectAsState()
            val core by CoreStatus.state.collectAsState()
            var darkTheme by remember { mutableStateOf(appearance.darkTheme()) }
            SideEffect { updateSystemBars(darkTheme) }
            HubTheme(darkTheme) {
                HubScreen(core, state,
                    start = { prepareService(HubVpnService.START_CORE) },
                    stop = { startService(Intent(this@MainActivity, HubVpnService::class.java).setAction(HubVpnService.STOP)) },
                    retry = { prepareService(HubVpnService.RETRY) },
                    startProbe = { prepareService(HubVpnService.START) },
                    notifications = if (Build.VERSION.SDK_INT >= 33) ({ notificationPermission.launch(Manifest.permission.POST_NOTIFICATIONS) }) else null,
                    darkTheme = darkTheme,
                    changeTheme = { value -> appearance.save(value).also { saved -> if (saved) darkTheme = value } },
                )
            }
        }
    }

    @Suppress("DEPRECATION") // Android 14 and below still draw these bars outside Compose.
    private fun updateSystemBars(darkTheme: Boolean) {
        setTheme(if (darkTheme) R.style.Theme_ConnectHub else R.style.Theme_ConnectHub_Light)
        val color = if (darkTheme) 0xFF05060F.toInt() else 0xFFF5F7FB.toInt()
        window.statusBarColor = color
        window.navigationBarColor = color
        WindowCompat.getInsetsController(window, window.decorView).apply {
            isAppearanceLightStatusBars = !darkTheme
            isAppearanceLightNavigationBars = !darkTheme
        }
    }

    override fun onSaveInstanceState(outState: Bundle) {
        outState.putString("requestedAction", requestedAction)
        super.onSaveInstanceState(outState)
    }

    private fun startDebugService() {
        startForegroundService(Intent(this, HubVpnService::class.java).setAction(requestedAction))
    }

    private fun prepareService(action: String) {
        requestedAction = action
        CoreStatus.preparationFailure("")
        val intent = VpnService.prepare(this)
        if (intent == null) startDebugService() else permission.launch(intent)
    }
}
