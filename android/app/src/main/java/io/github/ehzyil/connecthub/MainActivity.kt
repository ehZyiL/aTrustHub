package io.github.ehzyil.connecthub

import android.Manifest
import android.content.Intent
import android.net.VpnService
import android.os.Build
import android.os.Bundle
import androidx.activity.ComponentActivity
import androidx.activity.compose.setContent
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Button
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.unit.dp
import io.github.ehzyil.connecthub.core.ProbeStatus
import io.github.ehzyil.connecthub.core.CoreStatus
import io.github.ehzyil.connecthub.ui.CoreDebugScreen
import io.github.ehzyil.connecthub.vpn.HubVpnService

class MainActivity : ComponentActivity() {
    private var requestedAction = HubVpnService.START_CORE
    private val permission = registerForActivityResult(ActivityResultContracts.StartActivityForResult()) {
        if (it.resultCode == RESULT_OK) startDebugService()
        else ProbeStatus.publish(false, "未取得系统 VPN 授权")
    }
    private val notificationPermission = registerForActivityResult(ActivityResultContracts.RequestPermission()) { }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        requestedAction = savedInstanceState?.getString("requestedAction") ?: HubVpnService.START_CORE
        setContent {
            val state by ProbeStatus.state.collectAsState()
            val core by CoreStatus.state.collectAsState()
            MaterialTheme {
                Surface(modifier = Modifier.fillMaxSize()) {
                    Column(Modifier.padding(24.dp).verticalScroll(rememberScrollState()), verticalArrangement = Arrangement.spacedBy(12.dp)) {
                        Text("Connect Hub · Android 调试", style = MaterialTheme.typography.headlineSmall)
                        Text("可配置和控制网关会话，手动应用 IPv4 与 DNS 接管并选择应用。密码和会话默认仅留内存；选择保存后使用设备密钥加密。")
                        Text(state.detail)
                        Button(enabled = !state.running && !core.active, onClick = {
                            requestedAction = HubVpnService.START_CORE
                            val intent = VpnService.prepare(this@MainActivity)
                            if (intent == null) startDebugService() else permission.launch(intent)
                        }) { Text("启动应用核心") }
                        Button(enabled = !state.running && !core.active, onClick = {
                            requestedAction = HubVpnService.START
                            val intent = VpnService.prepare(this@MainActivity)
                            if (intent == null) startDebugService() else permission.launch(intent)
                        }) { Text("启动平台探针") }
                        Button(onClick = {
                            startService(Intent(this@MainActivity, HubVpnService::class.java).setAction(HubVpnService.STOP))
                        }) { Text("停止") }
                        if (core.active && !core.ready) Button(onClick = {
                            startService(Intent(this@MainActivity, HubVpnService::class.java).setAction(HubVpnService.RETRY))
                        }) { Text("重试恢复") }
                        if (Build.VERSION.SDK_INT >= 33) {
                            Button(onClick = { notificationPermission.launch(Manifest.permission.POST_NOTIFICATIONS) }) { Text("允许连接通知") }
                        }
                        CoreDebugScreen(core)
                        state.results.forEach { Text(it) }
                    }
                }
            }
        }
    }

    override fun onSaveInstanceState(outState: Bundle) {
        outState.putString("requestedAction", requestedAction)
        super.onSaveInstanceState(outState)
    }

    private fun startDebugService() {
        startForegroundService(Intent(this, HubVpnService::class.java).setAction(requestedAction))
    }
}
