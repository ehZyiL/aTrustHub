package io.github.ehzyil.connecthub.ui

import android.content.Intent
import android.graphics.BitmapFactory
import androidx.core.net.toUri
import androidx.compose.foundation.Image
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Button
import androidx.compose.material3.Checkbox
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.unit.dp
import io.github.ehzyil.connecthub.core.CoreSnapshot
import io.github.ehzyil.connecthub.core.CoreStatus
import org.json.JSONArray
import org.json.JSONObject
import kotlinx.coroutines.delay

@Composable
fun CoreDebugScreen(state: CoreSnapshot) {
    Text(state.detail)
    Text("恢复状态：${state.recoveryState}；尝试 ${state.recoveryAttempt}")
    if (state.firstFailure.isNotEmpty()) Text("首次故障：${state.firstFailure}")
    if (state.lastResult.isNotEmpty()) Text(state.lastResult)
    if (!state.ready) return
    val enabled = !state.busy
    Row {
        Checkbox(state.recoveryEnabled, { CoreStatus.saveRecoveryIntent(it) }, enabled = enabled)
        Text("允许系统重启服务时恢复已选择的连接意图")
    }
    Text("系统恢复只使用显式保存的意图和可用凭据；锁屏或认证失败可能等待处理，Always-on/lockdown 尚待设备验证。")
    Text("配置版本 ${state.revision}；密码和会话默认仅内存，可按接入点选择加密保存")
    Text("IPv4 接管：${state.tunState}${if (state.tunFailure.isNotEmpty()) " · ${state.tunFailure}" else ""}")
    var applicationMode by remember(state.applicationMode) { mutableStateOf(state.applicationMode) }
    var packages by remember(state.packages) { mutableStateOf(state.packages.joinToString("\n")) }
    var picking by remember { mutableStateOf(false) }
    Row {
        for ((mode, label) in listOf("all" to "全部", "include" to "仅选择", "exclude" to "排除选择")) {
            TextButton(enabled = enabled, onClick = { applicationMode = mode }) { Text(if (applicationMode == mode) "✓ $label" else label) }
        }
    }
    if (applicationMode != "all") {
        TextButton(enabled = enabled, onClick = { picking = true }) { Text("选择应用 · ${packages.lines().count { it.isNotBlank() }} 个包") }
        if (picking) ApplicationPicker(packages.lines().filter { it.isNotBlank() }.toSet(), { packages = it.sorted().joinToString("\n") }, { picking = false })
    }
    Button(enabled = enabled, onClick = {
        CoreStatus.capture(applicationMode, if (applicationMode == "all") emptyList() else packages.lines())
    }) { Text("应用 / 更新 IPv4 与 DNS 接管") }
    Text("首次应用接管后将自动同步资源和配置；自动更新失败请重试。公网 UDP 不支持。未选择的应用使用原网络，内部域名失败不会转公共 DNS。")
    var editor by remember { mutableStateOf<String?>(null) }
    var showEditor by remember { mutableStateOf(false) }
    Button(enabled = enabled, onClick = { editor = null; showEditor = true }) { Text("添加接入点") }
    if (showEditor) PointEditor(editor, enabled) { showEditor = false }
    state.points.forEach { point ->
        key(point.id) {
            var password by remember { mutableStateOf("") }
            var totp by remember { mutableStateOf("") }
            var saveCredentials by remember(point.saveCredentials) { mutableStateOf(point.saveCredentials) }
            var saveSessions by remember(point.saveSessions) { mutableStateOf(point.saveSessions) }
            var deleting by remember { mutableStateOf(false) }
            Row {
                TextButton(enabled = enabled, onClick = {
                    val list = JSONObject(state.config).getJSONArray("points")
                    editor = (0 until list.length()).map { list.getJSONObject(it) }.first { it.getString("id") == point.id }.toString()
                    showEditor = true
                }) { Text("编辑") }
                TextButton(enabled = enabled, onClick = { deleting = true }) { Text("删除") }
                TextButton(enabled = enabled && point.state == "online", onClick = { CoreStatus.resources(point.id) }) { Text("资源") }
            }
            if (deleting) AlertDialog(onDismissRequest = { deleting = false }, title = { Text("删除 ${point.name}？") },
                text = { Text("删除接入点及保存材料；本次 VPN 的历史保护仍保留。") },
                confirmButton = { TextButton(onClick = { CoreStatus.deletePoint(point.id); deleting = false }) { Text("删除") } },
                dismissButton = { TextButton(onClick = { deleting = false }) { Text("取消") } })
            Text("${point.name} · ${point.protocol} · ${point.state}${if (point.hasError) " · 连接失败" else ""}")
            if (point.recoveryState.isNotEmpty()) Text("${point.recoveryState} · 重试 ${point.recoveryAttempt}${if (point.firstFailure.isNotEmpty()) " · 首次故障 ${point.firstFailure}" else ""}")
            if (point.storageFailure.isNotEmpty()) Text("保存/读取失败：${point.storageFailure}；当前会话状态单独显示，旧密文保留")
            OutlinedTextField(password, { password = it.take(16384) }, label = { Text("本次密码（空则复用内存或已保存值）") },
                visualTransformation = PasswordVisualTransformation(), enabled = enabled, singleLine = true)
            OutlinedTextField(totp, { totp = it.take(16384) }, label = { Text("TOTP 密钥（可选）") },
                visualTransformation = PasswordVisualTransformation(), enabled = enabled, singleLine = true)
            Row {
                Checkbox(saveCredentials, { saveCredentials = it }, enabled = enabled)
                Text("加密保存密码 / TOTP")
            }
            Row {
                Checkbox(saveSessions, { saveSessions = it }, enabled = enabled)
                Text("加密保存会话")
            }
            Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                Button(enabled = enabled, onClick = {
                    CoreStatus.connect(point.id, password, totp, saveCredentials, saveSessions)
                    password = ""
                    totp = ""
                }) { Text("连接") }
                Button(enabled = enabled, onClick = { CoreStatus.disconnect(point.id) }) { Text("断开") }
                Button(enabled = enabled, onClick = { CoreStatus.logout(point.id) }) { Text("登出") }
            }
        }
    }
    state.resources?.let { page ->
        Text("资源 · ${page.pointID} · 共 ${page.total} 项")
        page.rows.forEach { row ->
            if (row.applicationID.isEmpty()) Text(row.label)
            else Row {
                Checkbox(!row.disabled, { CoreStatus.disableApplication(page.pointID, row.applicationID, !it) }, enabled = enabled)
                Text("${row.label}${if (row.disabled) " · 已停用" else ""}")
            }
        }
        if (page.next >= 0) TextButton(enabled = enabled, onClick = { CoreStatus.resources(page.pointID, page.next) }) { Text("下一页") }
        TextButton(enabled = enabled, onClick = { CoreStatus.resources(page.pointID) }) { Text("刷新首页") }
    }
    RoutePreview(state, enabled)
    DiagnosticPanel(state)
    state.authentication.forEach { authentication ->
        Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            Text("认证待办：${authentication.kind}")
            Button(enabled = enabled, onClick = { CoreStatus.details(authentication) }) { Text("处理") }
            TextButton(enabled = enabled, onClick = { CoreStatus.answer(authentication, "", true) }) { Text("取消") }
        }
    }
    var showConfig by remember { mutableStateOf(false) }
    TextButton(onClick = { showConfig = !showConfig }) { Text("调试配置") }
    if (showConfig) {
        var config by remember(state.config) { mutableStateOf(state.config) }
        OutlinedTextField(config, { if (it.length <= 2 * 1024 * 1024) config = it }, label = { Text("非秘密配置 JSON") },
            modifier = Modifier.fillMaxWidth().heightIn(max = 320.dp), enabled = enabled)
        Button(enabled = enabled, onClick = { CoreStatus.updateConfig(config) }) { Text("提交配置") }
    }
    state.details?.let { details ->
        key(details.pending.id) {
            var answer by remember { mutableStateOf("") }
            var remaining by remember { mutableStateOf(0L) }
            LaunchedEffect(details.pending.id) {
                while (true) { remaining = ((details.pending.expiresAt - System.currentTimeMillis()) / 1000).coerceAtLeast(0); delay(1000) }
            }
            val context = LocalContext.current
            val bitmap = remember(details.pending.id) {
                details.image?.let { bytes ->
                    runCatching {
                        val bounds = BitmapFactory.Options().apply { inJustDecodeBounds = true }
                        BitmapFactory.decodeByteArray(bytes, 0, bytes.size, bounds)
                        if (bounds.outWidth in 1..2048 && bounds.outHeight in 1..2048) {
                            BitmapFactory.decodeByteArray(bytes, 0, bytes.size)?.asImageBitmap()
                        } else null
                    }.getOrNull()
                }
            }
            AlertDialog(onDismissRequest = { CoreStatus.dismissDetails() }, title = { Text("认证：${details.pending.kind}") }, text = {
                Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    Text("剩余 $remaining 秒；关闭弹窗会保留待办，取消会终止本次认证。")
                    if (details.tip.isNotEmpty()) Text(details.tip)
                    bitmap?.let { Image(it, "验证码", Modifier.fillMaxWidth().heightIn(max = 180.dp)) }
                    if (details.url.isNotEmpty()) {
                        Text("实验性浏览器认证：仅在网关提供可返回结果时手动粘贴；自动移动回调尚未验收。")
                        TextButton(onClick = {
                            val uri = details.url.toUri()
                            if (uri.scheme in setOf("https", "http") && !uri.host.isNullOrEmpty()) {
                                runCatching { context.startActivity(Intent(Intent.ACTION_VIEW, uri)) }
                            }
                        }) { Text("打开认证页面") }
                    }
                    OutlinedTextField(answer, { answer = it.take(16384) }, label = { Text("验证码或认证结果") },
                        visualTransformation = PasswordVisualTransformation(), enabled = enabled)
                }
            }, confirmButton = {
                TextButton(enabled = enabled && remaining > 0 && answer.isNotBlank(), onClick = {
                    CoreStatus.answer(details.pending, answer, false)
                    answer = ""
                }) { Text("提交") }
            }, dismissButton = {
                TextButton(enabled = enabled, onClick = { CoreStatus.answer(details.pending, "", true) }) { Text("取消认证") }
            })
        }
    }
}
