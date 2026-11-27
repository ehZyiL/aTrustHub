package io.github.ehzyil.connecthub.ui

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Checkbox
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.unit.dp
import io.github.ehzyil.connecthub.core.CoreStatus
import org.json.JSONArray
import org.json.JSONObject
import java.util.UUID

@Composable
internal fun PointEditor(source: String?, enabled: Boolean, dismiss: () -> Unit) {
    val point = remember(source) { source?.let { JSONObject(it) } ?: JSONObject().put("id", UUID.randomUUID().toString()) }
    var name by remember { mutableStateOf(point.optString("name")) }
    var server by remember { mutableStateOf(point.optString("server")) }
    var username by remember { mutableStateOf(point.optString("username")) }
    var port by remember { mutableStateOf(point.optInt("port", 443).toString()) }
    var protocol by remember { mutableStateOf(point.optString("protocol", "atrust")) }
    var auth by remember { mutableStateOf(point.optString("authMode", "psw")) }
    var domain by remember { mutableStateOf(point.optString("loginDomain")) }
    var domains by remember { mutableStateOf(point.optJSONArray("internalDomains")?.let { list -> (0 until list.length()).joinToString("\n") { list.getString(it) } } ?: "") }
    var inPool by remember { mutableStateOf(point.optBoolean("inPool", true)) }
    AlertDialog(onDismissRequest = dismiss, title = { Text(if (source == null) "添加接入点" else "编辑接入点") }, text = {
        Column(Modifier.verticalScroll(rememberScrollState()), verticalArrangement = Arrangement.spacedBy(8.dp)) {
            OutlinedTextField(name, { name = it.take(256) }, label = { Text("名称") }, enabled = enabled)
            OutlinedTextField(server, { server = it.take(253) }, label = { Text("服务器主机名或 IPv4") }, enabled = enabled)
            OutlinedTextField(port, { port = it.take(5) }, label = { Text("端口") }, enabled = enabled)
            OutlinedTextField(username, { username = it.take(1024) }, label = { Text("账号") }, enabled = enabled)
            OutlinedTextField(domain, { domain = it.take(1024) }, label = { Text("认证域") }, enabled = enabled)
            Row {
                for ((value, label) in listOf("atrust" to "aTrust", "easyconnect" to "EasyConnect")) {
                    TextButton(enabled = enabled, onClick = { protocol = value; auth = "psw" }) { Text(if (protocol == value) "✓ $label" else label) }
                }
            }
            Text("认证方式")
            Row {
                val modes = if (protocol == "easyconnect") listOf("psw" to "密码") else listOf("psw" to "密码", "sso" to "SSO", "wecom" to "企业微信")
                for ((value, label) in modes) TextButton(enabled = enabled, onClick = { auth = value }) { Text(if (auth == value) "✓ $label" else label) }
            }
            if (auth != "psw") Text("外部认证为实验入口，仅支持浏览器后手动返回结果；移动回调兼容性未验收。")
            OutlinedTextField(domains, { domains = it.take(16384) }, label = { Text("内部域名后缀，每行一个") }, enabled = enabled)
            Row { Checkbox(inPool, { inPool = it }, enabled = enabled); Text("参与统一资源路由") }
            Text("修改协议、服务器、账号或认证域将使旧保存材料失效。")
        }
    }, confirmButton = {
        TextButton(enabled = enabled && name.isNotBlank() && server.isNotBlank() && port.toIntOrNull() in 1..65535, onClick = {
            val next = JSONObject(point.toString()).put("name", name.trim()).put("server", server.trim()).put("port", port.toInt())
                .put("username", username).put("loginDomain", domain).put("protocol", protocol).put("authMode", auth)
                .put("internalDomains", JSONArray(domains.lines().map { it.trim() }.filter { it.isNotEmpty() }))
                .put("socksPort", 0).put("autoConnect", false).put("inPool", inPool)
            CoreStatus.savePoint(next.toString())
            dismiss()
        }) { Text("保存") }
    }, dismissButton = { TextButton(onClick = dismiss) { Text("取消") } })
}
