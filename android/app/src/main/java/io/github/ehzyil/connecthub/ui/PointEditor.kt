package io.github.ehzyil.connecthub.ui

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material3.Button
import androidx.compose.material3.FilterChip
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
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.text.input.VisualTransformation
import androidx.compose.ui.unit.dp
import io.github.ehzyil.connecthub.core.CoreStatus
import io.github.ehzyil.connecthub.core.CoreSnapshot
import io.github.ehzyil.connecthub.core.CredentialUpdate
import org.json.JSONArray
import org.json.JSONObject
import java.util.UUID

@Composable
internal fun PointEditor(source: String?, enabled: Boolean, dismiss: () -> Unit,
                         save: (String, String, CredentialUpdate) -> String = { point, address, credentials -> CoreStatus.savePoint(point, address, credentials) },
                         state: CoreSnapshot = CoreSnapshot(), saved: (String, Boolean) -> Unit = { _, _ -> dismiss() }, connectOnSave: Boolean = false,
                         readCertificateOnOpen: Boolean = false,
                         inspectGateway: (String, String, String) -> String = { address, protocol, kind -> CoreStatus.inspectGateway(address, protocol, kind) }) {
    val draftID = rememberSaveable { source?.let { JSONObject(it).getString("id") } ?: UUID.randomUUID().toString() }
    val point = remember(source) { source?.let { JSONObject(it) } ?: JSONObject().put("id", draftID) }
    var name by rememberSaveable(draftID) { mutableStateOf(point.optString("name")) }
    var server by rememberSaveable(draftID) { mutableStateOf(point.optString("server").let {
        if (it.isEmpty()) "" else "${if (':' in it) "[$it]" else it}:${point.optInt("port", 443)}"
    }) }
    var username by rememberSaveable(draftID) { mutableStateOf(point.optString("username")) }
    var protocol by rememberSaveable(draftID) { mutableStateOf(point.optString("protocol", "easyconnect")) }
    var auth by rememberSaveable(draftID) { mutableStateOf(point.optString("authMode", "psw")) }
    var domain by rememberSaveable(draftID) { mutableStateOf(point.optString("loginDomain")) }
    val status = state.points.firstOrNull { it.id == draftID }
    // Secrets remain in this editor's memory and never enter config or Bundle.
    var password by remember(draftID) { mutableStateOf("") }
    var totp by remember(draftID) { mutableStateOf("") }
    var passwordVisible by remember(draftID) { mutableStateOf(false) }
    var loginAdvanced by rememberSaveable(draftID) { mutableStateOf(false) }
    var saveCredentials by rememberSaveable(draftID) { mutableStateOf(status?.saveCredentials ?: false) }
    var saveSessions by rememberSaveable(draftID) { mutableStateOf(status?.saveSessions ?: false) }
    var resetInvalidated by remember(draftID) { mutableStateOf(false) }
    val resetRequest = remember(draftID) { UUID.randomUUID().toString() }
    var domains by rememberSaveable(draftID) { mutableStateOf(point.optJSONArray("internalDomains")?.let { list -> (0 until list.length()).joinToString("\n") { list.getString(it) } }.orEmpty()) }
    var remoteDNS by rememberSaveable(draftID) { mutableStateOf(point.optString("remoteDNS")) }
    var pin by rememberSaveable(draftID) { mutableStateOf(point.optString("certificateSHA256")) }
    var health by rememberSaveable(draftID) { mutableStateOf(point.optString("healthTarget")) }
    var inPool by rememberSaveable(draftID) { mutableStateOf(point.optBoolean("inPool", true)) }
    var advanced by rememberSaveable(draftID) { mutableStateOf(readCertificateOnOpen) }
    var operation by rememberSaveable(draftID) { mutableStateOf("") }
    var connectAfterSave by rememberSaveable(draftID) { mutableStateOf(false) }
    var inspectionOperation by remember { mutableStateOf("") }
    var requestedInspection by remember { mutableStateOf("") }
    val inspectionResult = state.operations.firstOrNull { it.id == inspectionOperation }
    val inspection = state.inspection?.takeIf { it.operationID == inspectionOperation && it.address == server.trim() && it.kind == requestedInspection && inspectionResult?.state == "accepted" }
    val result = state.operations.firstOrNull { it.id == operation }
    val submitting = result?.state == "pending"
    LaunchedEffect(result) {
        if (result?.state == "accepted") saved(point.getString("id"), connectAfterSave)
    }
    LaunchedEffect(draftID, readCertificateOnOpen) {
        if (readCertificateOnOpen && protocol == "easyconnect" && server.isNotBlank()) {
            advanced = true
            requestedInspection = "certificate"
            inspectionOperation = inspectGateway(server.trim(), protocol, "certificate")
        }
    }
    val pinValue = pin.trim().replace(":", "").lowercase()
    val serverError = server.isNotEmpty() && (server.any { it.isWhitespace() || it.code < 32 } || server.length > 2048)
    val dnsError = remoteDNS.isNotBlank() && !validIPv4(remoteDNS.trim())
    val pinError = pinValue.isNotEmpty() && !pinValue.matches(Regex("[a-f0-9]{64}"))
    val domainsValue = domains.split('\n', ',').map { it.trim() }.filter { it.isNotEmpty() }.distinct()
    val domainsError = domainsValue.any { it.any { c -> c.isWhitespace() || c in "/:*?\\" } || validIPv4(it) }
    val passwordLogin = protocol == "easyconnect" || auth in listOf("psw", "auto", "")
    val sameLogin = source != null && protocol == point.optString("protocol", "easyconnect") &&
        username == point.optString("username") && domain == point.optString("loginDomain") &&
        server == point.optString("server").let { "${if (':' in it) "[$it]" else it}:${point.optInt("port", 443)}" }
    val passwordAvailable = sameLogin && status?.passwordAvailable == true && !resetInvalidated
    val valid = name.isNotBlank() && server.isNotBlank() && (!passwordLogin || username.isNotBlank()) && !serverError && !dnsError && !pinError && !domainsError
    val canConnect = valid && (!passwordLogin || password.isNotEmpty() || passwordAvailable)
    fun submit(connect: Boolean) {
        val next = JSONObject(point.toString()).put("name", name.trim())
            .put("username", if (passwordLogin) username else "").put("loginDomain", domain).put("protocol", protocol).put("authMode", auth)
            .put("internalDomains", JSONArray(domainsValue)).put("remoteDNS", remoteDNS.trim())
            .put("certificateSHA256", pinValue).put("healthTarget", health.trim())
            .put("socksPort", 0).put("autoConnect", false).put("inPool", inPool)
        connectAfterSave = connect
        operation = save(next.toString(), server.trim(), CredentialUpdate(if (passwordLogin) password else "", if (passwordLogin) totp else "", saveCredentials, saveSessions, if (resetInvalidated) resetRequest else ""))
    }
    FormPage(if (source == null) "添加接入点" else "编辑接入点", dismiss, footer = {
        val connect = source == null || connectOnSave
        Button(modifier = Modifier.fillMaxWidth().testTag("save-point"), enabled = enabled && (if (connect) canConnect else valid) && !submitting,
            onClick = { submit(connect) }) { Text(if (submitting) "正在保存…" else if (connect) "保存并连接" else "保存修改") }
        if (connect) TextButton(onClick = { submit(false) }, enabled = enabled && valid && !submitting, modifier = Modifier.fillMaxWidth()) { Text("仅保存，稍后连接") }
    }) {
        if (result?.state == "failed") Text(failureMessage(result.code), color = MaterialTheme.colorScheme.error)
        SectionCard("基本信息") {
            Field(name, { name = it.take(256) }, "接入点名称", enabled, tag = "point-name")
            Row(horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                listOf("easyconnect" to "EasyConnect", "atrust" to "aTrust").forEach { (value, label) ->
                    FilterChip(protocol == value, { if (protocol != value) { protocol = value; auth = "psw"; pin = ""; inspectionOperation = "" } }, { Text(label) }, enabled = enabled)
                }
            }
        }
        SectionCard("服务器") {
            Field(server, { server = it.take(2048); pin = ""; inspectionOperation = "" }, "接入地址", enabled, "可粘贴 https://vpn.example.com:443 或主机名:端口，默认端口 443；更改地址后需重新确认证书", serverError, tag = "point-server")
        }
        SectionCard("登录信息") {
            if (status?.storageFailure == "storage_key_invalidated") {
                Text("设备密钥已失效，旧密码和会话无法解密。接入点配置仍保留。", color = MaterialTheme.colorScheme.error)
                ToggleRow("重置失效的本机凭据", "保存时清除所有接入点无法解密的密码和会话；其他接入点也需要重新输入密码。", resetInvalidated, enabled) { resetInvalidated = it }
            }
            if (protocol == "atrust") {
                Text("认证方式", style = MaterialTheme.typography.labelLarge)
                Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    listOf("psw" to "密码", "sso" to "SSO", "wecom" to "企业微信").forEach { (value, label) ->
                        FilterChip(auth == value, { auth = value }, { Text(label) }, enabled = enabled)
                    }
                }
                if (auth != "psw") Text("外部认证目前支持浏览器完成后手动回填结果。", style = MaterialTheme.typography.bodySmall)
                TextButton(enabled = enabled && server.isNotBlank() && !serverError, onClick = {
                    requestedInspection = "methods"
                    inspectionOperation = CoreStatus.inspectGateway(server.trim(), protocol, "methods")
                }) { Text(if (inspectionResult?.state == "pending") "正在检测…" else "检测网关认证方式") }
                inspection?.methods?.forEach { method ->
                    val mode = when (method.type) {
                        "auth/psw" -> "psw"
                        "auth/qywechat" -> "wecom"
                        "auth/httpsOauth2", "auth/cas" -> "sso"
                        else -> null
                    }
                    TextButton(enabled = enabled && mode != null, onClick = {
                        auth = mode ?: return@TextButton
                        domain = method.domain
                    }) { Text("${method.name.ifEmpty { method.type }}${if (method.domain.isEmpty()) "" else " · ${method.domain}"}${if (mode == null) " · 暂不支持" else ""}") }
                }
                if (requestedInspection == "methods" && inspectionResult?.state == "failed") Text(failureMessage(inspectionResult.code), color = MaterialTheme.colorScheme.error)
            }
            if (protocol == "easyconnect" || auth in listOf("psw", "auto")) Field(username, { username = it.take(1024) }, "账号", enabled, tag = "point-username")
            if (protocol == "atrust") Field(domain, { domain = it.take(1024) }, "认证域（选填）", enabled)
            if (passwordLogin) {
                OutlinedTextField(password, { password = it.take(16384) }, label = { Text("密码") }, enabled = enabled,
                    modifier = Modifier.fillMaxWidth().testTag("point-password"), singleLine = true,
                    visualTransformation = if (passwordVisible) VisualTransformation.None else PasswordVisualTransformation(),
                    supportingText = { Text(if (passwordAvailable) "已有可用密码，留空保留" else "请输入登录密码") },
                    trailingIcon = { TextButton(onClick = { passwordVisible = !passwordVisible }) { Text(if (passwordVisible) "隐藏" else "显示") } })
                Text("验证码会在连接时自动显示。", style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                ToggleRow("记住登录凭据", "在本机加密保存密码和动态口令密钥", saveCredentials, enabled) { saveCredentials = it }
            }
            TextButton(onClick = { loginAdvanced = !loginAdvanced }) { Text(if (loginAdvanced) "收起登录选项" else "更多登录选项") }
            if (loginAdvanced) {
                ToggleRow("记住登录会话", "在本机加密保存会话，减少重复验证", saveSessions, enabled) { saveSessions = it }
                if (passwordLogin) OutlinedTextField(totp, { totp = it.take(16384) }, label = { Text("TOTP 密钥（选填）") }, enabled = enabled,
                    modifier = Modifier.fillMaxWidth().testTag("point-totp"), singleLine = true,
                    visualTransformation = PasswordVisualTransformation(),
                    supportingText = { Text("留空保留已有密钥；也可以连接时手动输入动态口令") })
            }
        }
        TextButton(onClick = { advanced = !advanced }, modifier = Modifier.fillMaxWidth()) {
            Text(if (advanced) "收起高级设置" else "展开高级设置 · DNS / 证书 / 路由")
        }
        if (advanced) {
            SectionCard("网络与资源") {
                Field(remoteDNS, { remoteDNS = it.take(15) }, "VPN DNS（选填）", enabled,
                    if (dnsError) "请输入有效的 IPv4 地址" else "留空时使用网关下发的 DNS", dnsError, KeyboardType.Ascii)
                OutlinedTextField(domains, { domains = it.take(16384) }, modifier = Modifier.fillMaxWidth(), enabled = enabled,
                    label = { Text("内部域名后缀（选填）") }, minLines = 3, maxLines = 6, isError = domainsError,
                    supportingText = { Text(if (domainsError) "请填写域名后缀，不含协议、路径或 IP" else "每行一个，也可用逗号分隔") })
                ToggleRow("参与统一资源路由", "允许此接入点提供内网资源", inPool, enabled) { inPool = it }
                Field(health, { health = it.take(512) }, "连通性测试目标（选填）", enabled)
            }
            SectionCard("服务器证书") {
                Field(pin, { pin = it.take(95) }, "证书 SHA-256（选填）", enabled,
                    if (pinError) "请输入 64 位十六进制指纹" else if (protocol == "easyconnect") "验证 EasyConnect 网关证书；已有指纹会完整保留" else "aTrust 当前尚不校验此指纹", pinError)
                if (protocol == "easyconnect") {
                    TextButton(enabled = enabled && server.isNotBlank() && !serverError, onClick = {
                        requestedInspection = "certificate"
                        inspectionOperation = CoreStatus.inspectGateway(server.trim(), protocol, "certificate")
                    }) { Text(if (inspectionResult?.state == "pending") "正在读取证书…" else "读取网关证书") }
                    if (requestedInspection == "certificate" && inspectionResult?.state == "failed") Text(failureMessage(inspectionResult.code), color = MaterialTheme.colorScheme.error)
                    inspection?.takeIf { it.fingerprint.isNotEmpty() }?.let { certificate ->
                        Text("颁发给：${certificate.subject}")
                        Text("颁发者：${certificate.issuer}")
                        Text("有效期：${java.time.Instant.ofEpochSecond(certificate.notBefore)} 至 ${java.time.Instant.ofEpochSecond(certificate.notAfter)}")
                        Text("SHA-256：${certificate.fingerprint}")
                        Text("请通过可信渠道核对指纹。读取证书本身不表示可信；确认后只对此接入点生效。")
                        TextButton(enabled = enabled, onClick = { pin = certificate.fingerprint }) { Text("确认此指纹并用于连接") }
                    }
                }
            }
        }
        Text("修改服务器、协议、账号或认证域后，需要重新认证。", style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
    }
}

@Composable
internal fun Field(value: String, change: (String) -> Unit, label: String, enabled: Boolean, help: String = "", error: Boolean = false,
                   keyboard: KeyboardType = KeyboardType.Text, tag: String = label) {
    OutlinedTextField(value, change, modifier = Modifier.fillMaxWidth().testTag(tag), label = { Text(label) }, enabled = enabled,
        singleLine = true, isError = error, keyboardOptions = KeyboardOptions(keyboardType = keyboard),
        supportingText = if (help.isNotEmpty()) ({ Text(help) }) else null)
}

private fun validIPv4(value: String): Boolean {
    val parts = value.split('.')
    return parts.size == 4 && parts.all { it.isNotEmpty() && it.all(Char::isDigit) && it.toIntOrNull() in 0..255 }
}
