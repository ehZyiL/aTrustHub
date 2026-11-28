package io.github.ehzyil.connecthub.ui

import android.content.Intent
import android.graphics.BitmapFactory
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Button
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.mutableLongStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.unit.dp
import androidx.compose.ui.window.DialogProperties
import androidx.compose.ui.window.SecureFlagPolicy
import androidx.core.net.toUri
import io.github.ehzyil.connecthub.core.AuthenticationStatus
import io.github.ehzyil.connecthub.core.CoreSnapshot
import io.github.ehzyil.connecthub.core.CoreStatus
import kotlinx.coroutines.delay

@Composable
internal fun AuthenticationPrompt(
    state: CoreSnapshot,
    load: (AuthenticationStatus) -> Unit = CoreStatus::details,
    answer: (AuthenticationStatus, String, Boolean) -> Unit = CoreStatus::answer,
    dismiss: () -> Unit = CoreStatus::dismissDetails,
) {
    var deferred by remember { mutableStateOf(emptySet<String>()) }
    var browserFailure by remember { mutableStateOf(false) }
    LaunchedEffect(state.authentication) { deferred = deferred.intersect(state.authentication.map { it.id }.toSet()) }
    val pending = state.authentication.firstOrNull { it.id !in deferred }
    if (state.authentication.isNotEmpty() && pending == null) {
        TextButton(onClick = { deferred = emptySet() }, modifier = Modifier.fillMaxWidth()) {
            Text("有 ${state.authentication.size} 项认证待完成 · 继续认证")
        }
    }
    if (pending == null) return
    key(pending.id) {
        val details = state.details?.takeIf { it.pending == pending }
        val failure = state.authenticationFailure.takeIf { state.authenticationFailureID == pending.id }.orEmpty()
        LaunchedEffect(pending) { if (details == null) load(pending) }
        var value by remember { mutableStateOf("") }
        var remaining by remember { mutableLongStateOf(0L) }
        LaunchedEffect(pending) {
            while (true) {
                remaining = ((pending.expiresAt - System.currentTimeMillis()) / 1000).coerceAtLeast(0)
                delay(1000)
            }
        }
        val bitmap = remember(details?.image) {
            details?.image?.let { bytes ->
                runCatching {
                    val bounds = BitmapFactory.Options().apply { inJustDecodeBounds = true }
                    BitmapFactory.decodeByteArray(bytes, 0, bytes.size, bounds)
                    if (bounds.outWidth in 1..2048 && bounds.outHeight in 1..2048) {
                        BitmapFactory.decodeByteArray(bytes, 0, bytes.size)?.asImageBitmap()
                    } else null
                }.getOrNull()
            }
        }
        val title = when (pending.kind) {
            "captcha" -> "输入图片验证码"
            "sms" -> "输入短信验证码"
            "totp" -> "输入动态口令"
            "external" -> "完成网页认证"
            else -> "完成身份验证"
        }
        val pointName = state.points.firstOrNull { it.id == pending.pointID }?.name.orEmpty()
        val context = LocalContext.current
        fun defer() { deferred = deferred + pending.id; value = ""; dismiss() }
        AlertDialog(onDismissRequest = ::defer, properties = DialogProperties(securePolicy = SecureFlagPolicy.SecureOn), title = { Text(title) }, text = {
            Column(Modifier.fillMaxWidth().verticalScroll(rememberScrollState()), verticalArrangement = Arrangement.spacedBy(16.dp)) {
                if (pointName.isNotEmpty()) Text(pointName, style = MaterialTheme.typography.titleSmall)
                Text(if (remaining > 0) "请在 ${remaining} 秒内完成验证" else "验证码已过期，请取消后重新连接", color = MaterialTheme.colorScheme.onSurfaceVariant)
                if (details == null && failure.isEmpty()) {
                    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(12.dp), verticalAlignment = Alignment.CenterVertically) {
                        CircularProgressIndicator()
                        Text(if (pending.kind == "captcha") "正在加载验证码…" else "正在加载认证信息…")
                    }
                }
                if (details != null) {
                    if (details.tip.isNotEmpty()) Text(details.tip)
                    if (pending.kind == "captcha") {
                        if (bitmap != null) Image(bitmap, "图片验证码", Modifier.testTag("captcha-image").fillMaxWidth().height(112.dp)
                            .background(Color.White).padding(12.dp), contentScale = ContentScale.Fit)
                        else Text("验证码图片无法显示，请重试加载；仍失败可取消后重新连接。", color = MaterialTheme.colorScheme.error)
                    }
                    if (details.url.isNotEmpty()) {
                        Text("在浏览器完成认证后，粘贴返回结果。当前支持手动回填。")
                        Button(onClick = {
                            val uri = details.url.toUri()
                            browserFailure = if (uri.scheme in setOf("https", "http") && !uri.host.isNullOrEmpty() && uri.userInfo == null) {
                                runCatching { context.startActivity(Intent(Intent.ACTION_VIEW, uri)) }.isFailure
                            } else true
                        }) { Text("打开认证页面") }
                        if (browserFailure) Text("无法打开认证页面，请检查是否安装了浏览器；仍失败可取消后重新连接。", color = MaterialTheme.colorScheme.error)
                    }
                }
                if (failure.isNotEmpty()) Text(failureMessage(failure), color = MaterialTheme.colorScheme.error)
                if (failure.isNotEmpty() || (details != null && pending.kind == "captcha" && bitmap == null)) {
                    TextButton(enabled = !state.busy && remaining > 0, onClick = { load(pending) }) { Text("重试加载") }
                }
                if (details != null) OutlinedTextField(value, { value = it.take(16384) }, modifier = Modifier.fillMaxWidth().testTag("authentication-answer"),
                    label = { Text(if (pending.kind == "external") "认证返回结果" else "验证码") }, singleLine = true,
                    keyboardOptions = KeyboardOptions(keyboardType = if (pending.kind in listOf("sms", "totp")) KeyboardType.Number else KeyboardType.Ascii),
                    enabled = !state.busy && remaining > 0)
                TextButton(onClick = ::defer) { Text("稍后处理") }
            }
        }, confirmButton = {
            TextButton(enabled = !state.busy && details != null && remaining > 0 && value.isNotBlank() && (pending.kind != "captcha" || bitmap != null),
                onClick = { answer(pending, value, false); value = "" }) { Text("提交验证") }
        }, dismissButton = {
            TextButton(enabled = !state.busy, onClick = { answer(pending, "", true); value = "" }) { Text("取消认证") }
        })
    }
}
