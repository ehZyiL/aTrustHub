package io.github.ehzyil.connecthub.ui

import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.material3.Button
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.text.input.VisualTransformation
import io.github.ehzyil.connecthub.core.CoreStatus
import io.github.ehzyil.connecthub.core.PointStatus
import io.github.ehzyil.connecthub.core.CoreSnapshot
import org.json.JSONObject

@Composable
internal fun ConnectPage(point: PointStatus, config: JSONObject?, enabled: Boolean, dismiss: () -> Unit, state: CoreSnapshot = CoreSnapshot()) {
    // Credentials intentionally do not use rememberSaveable or enter a Bundle.
    var password by remember { mutableStateOf("") }
    var totp by remember { mutableStateOf("") }
    var visible by remember { mutableStateOf(false) }
    var advanced by rememberSaveable(point.id) { mutableStateOf(false) }
    var saveCredentials by rememberSaveable(point.id) { mutableStateOf(point.saveCredentials) }
    var saveSessions by rememberSaveable(point.id) { mutableStateOf(point.saveSessions) }
    var confirmCapture by rememberSaveable(point.id) { mutableStateOf(true) }
    var operation by rememberSaveable(point.id) { mutableStateOf("") }
    val result = state.operations.firstOrNull { it.id == operation }
    val pending = result?.state == "pending" || point.state in setOf("connecting", "authenticating", "reconnecting")
    val waitingAuthentication = state.authentication.any { it.pointID == point.id }
    LaunchedEffect(point.state, result?.state) { if (point.state == "online") dismiss() }
    LaunchedEffect(result?.state) { if (result?.state == "accepted") { password = ""; totp = "" } }
    val passwordLogin = config?.optString("authMode", "psw") in listOf(null, "", "psw", "auto")
    FormPage("连接接入点", dismiss, footer = {
        Button(onClick = {
            operation = CoreStatus.connect(point.id, password, totp, saveCredentials, saveSessions, confirmCapture)
        }, enabled = enabled && !pending && (state.captureConfigured || confirmCapture) &&
            (!passwordLogin || password.isNotEmpty() || point.passwordAvailable), modifier = Modifier.fillMaxWidth().testTag("connect-submit")) {
            Text(if (pending) { if (waitingAuthentication) "请完成身份验证" else "正在连接…" } else "连接并启用内网访问")
        }
        if (pending) TextButton(enabled = enabled, onClick = { operation = CoreStatus.disconnect(point.id) }, modifier = Modifier.fillMaxWidth()) { Text("取消连接") }
    }) {
        if (result?.state == "failed") Text(failureMessage(result.code), color = MaterialTheme.colorScheme.error)
        else if (point.hasError && result?.generation == point.generation) Text(failureMessage(point.failureCode), color = MaterialTheme.colorScheme.error)
        SectionCard(point.name, if (point.protocol == "easyconnect") "EasyConnect" else "aTrust") {
            config?.let {
                Text("${it.optString("server")}:${it.optInt("port", 443)}", style = MaterialTheme.typography.bodyMedium)
                if (it.optString("username").isNotEmpty()) Text(it.optString("username"), style = MaterialTheme.typography.bodyLarge)
            }
        }
        if (passwordLogin) SectionCard("登录密码") {
            OutlinedTextField(password, { password = it.take(16384) }, label = { Text("密码") }, modifier = Modifier.fillMaxWidth().testTag("connect-password"),
                visualTransformation = if (visible) VisualTransformation.None else PasswordVisualTransformation(), singleLine = true, enabled = enabled,
                supportingText = { Text(if (point.passwordAvailable) "已有可用密码，留空沿用" else "请输入网关登录密码") },
                trailingIcon = { TextButton(onClick = { visible = !visible }) { Text(if (visible) "隐藏" else "显示") } })
            Text("需要图片验证码、短信或动态口令时，会自动打开验证窗口。", style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
        }
        SectionCard("保存选项") {
            ToggleRow("记住登录凭据", "使用这台设备的密钥加密保存密码和 TOTP。", saveCredentials, enabled) { saveCredentials = it }
            ToggleRow("记住登录会话", "使用设备密钥加密保存网关会话。", saveSessions, enabled) { saveSessions = it }
        }
        SectionCard("内网访问范围") {
            if (state.captureConfigured) Text("连接后自动应用：${captureScopeLabel(state.applicationMode, state.packages.size)}")
            else ToggleRow("连接后接管全部应用的内网访问", "首次确认后沿用此范围；之后可在连接页调整手机应用。", confirmCapture, enabled) { confirmCapture = it }
            Text("当前接管 IPv4 和 DNS；内网目标遵循网关授权，公网 UDP 暂不支持。", style = MaterialTheme.typography.bodySmall)
        }
        TextButton(onClick = { advanced = !advanced }, modifier = Modifier.fillMaxWidth()) { Text(if (advanced) "收起动态口令设置" else "动态口令设置（选填）") }
        if (advanced) SectionCard("TOTP 密钥") {
            OutlinedTextField(totp, { totp = it.take(16384) }, label = { Text("TOTP 密钥") }, modifier = Modifier.fillMaxWidth(),
                visualTransformation = PasswordVisualTransformation(), singleLine = true, enabled = enabled,
                supportingText = { Text("仅在网关使用 TOTP 时填写；也可以连接后手动输入动态口令。") })
        }
    }
}
