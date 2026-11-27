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
import io.github.ehzyil.connecthub.vpn.HubVpnService

class MainActivity : ComponentActivity() {
    private val permission = registerForActivityResult(ActivityResultContracts.StartActivityForResult()) {
        if (it.resultCode == RESULT_OK) startProbe()
        else ProbeStatus.publish(false, "未取得系统 VPN 授权")
    }
    private val notificationPermission = registerForActivityResult(ActivityResultContracts.RequestPermission()) { }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        setContent {
            val state by ProbeStatus.state.collectAsState()
            MaterialTheme {
                Surface(modifier = Modifier.fillMaxSize()) {
                    Column(Modifier.padding(24.dp).verticalScroll(rememberScrollState()), verticalArrangement = Arrangement.spacedBy(12.dp)) {
                        Text("Connect Hub · Android 平台探针", style = MaterialTheme.typography.headlineSmall)
                        Text("此版本验证安装、进程和系统 VPN 接口，尚不提供真实网关连接。")
                        Text(state.detail)
                        Button(enabled = !state.running, onClick = {
                            val intent = VpnService.prepare(this@MainActivity)
                            if (intent == null) startProbe() else permission.launch(intent)
                        }) { Text("启动平台探针") }
                        Button(onClick = {
                            startService(Intent(this@MainActivity, HubVpnService::class.java).setAction(HubVpnService.STOP))
                        }) { Text("停止") }
                        if (Build.VERSION.SDK_INT >= 33) {
                            Button(onClick = { notificationPermission.launch(Manifest.permission.POST_NOTIFICATIONS) }) { Text("允许连接通知") }
                        }
                        state.results.forEach { Text(it) }
                    }
                }
            }
        }
    }

    private fun startProbe() {
        startForegroundService(Intent(this, HubVpnService::class.java).setAction(HubVpnService.START))
    }
}
