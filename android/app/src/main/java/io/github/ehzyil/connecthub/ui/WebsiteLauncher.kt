package io.github.ehzyil.connecthub.ui

import android.content.ComponentName
import android.content.Intent
import android.content.pm.PackageManager
import androidx.core.net.toUri
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.material3.Button
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.unit.dp
import io.github.ehzyil.connecthub.core.CoreSnapshot
import io.github.ehzyil.connecthub.core.CoreStatus

private data class BrowserChoice(val component: ComponentName, val label: String, val uid: Int)

@Composable
internal fun WebsiteLauncher(url: String, state: CoreSnapshot, dismiss: () -> Unit, opened: () -> Unit, goConnect: () -> Unit) {
    val context = LocalContext.current
    val browsers = remember(url) {
        val probe = Intent(Intent.ACTION_VIEW, "https://example.com/".toUri()).addCategory(Intent.CATEGORY_BROWSABLE)
        @Suppress("DEPRECATION")
        context.packageManager.queryIntentActivities(probe, PackageManager.MATCH_ALL).map { result ->
            BrowserChoice(ComponentName(result.activityInfo.packageName, result.activityInfo.name), result.loadLabel(context.packageManager).toString(), result.activityInfo.applicationInfo.uid)
        }.distinctBy { it.component }.filter { it.uid != context.applicationInfo.uid }.sortedBy { it.label }
    }
    var selected by remember { mutableStateOf<BrowserChoice?>(null) }
    var captureOperation by remember { mutableStateOf("") }
    var failure by remember { mutableStateOf("") }
    val scopeSynchronized = state.applicationMode == state.appliedApplicationMode && state.packages.toSet() == state.appliedPackages.toSet()
    fun currentPackages(browser: BrowserChoice): Set<String>? = runCatching {
        @Suppress("DEPRECATION")
        val current = context.packageManager.getApplicationInfo(browser.component.packageName, 0)
        val related = context.packageManager.getPackagesForUid(browser.uid).orEmpty().toSet()
        related.takeIf { current.uid == browser.uid && current.uid != context.applicationInfo.uid && browser.component.packageName in it }
    }.getOrNull()
    fun isCaptured(browser: BrowserChoice): Boolean {
        val packages = currentPackages(browser) ?: return false
        return when (state.appliedApplicationMode) {
            "all" -> true
            "include" -> packages.any { it in state.appliedPackages }
            "exclude" -> packages.none { it in state.appliedPackages }
            else -> false
        }
    }
    fun launch(browser: BrowserChoice) {
        if (websiteURL(url) != url) { failure = "网站地址无效，请重新编辑。"; return }
        if (state.tunState != "running" || !isCaptured(browser)) { failure = "所选浏览器尚未被当前接管范围覆盖。"; return }
        try {
            @Suppress("DEPRECATION")
            val current = context.packageManager.getApplicationInfo(browser.component.packageName, 0)
            if (current.uid != browser.uid || current.uid == context.applicationInfo.uid) {
                failure = "浏览器已变化，请返回后重新选择。"; return
            }
            context.startActivity(Intent(Intent.ACTION_VIEW, url.toUri()).addCategory(Intent.CATEGORY_BROWSABLE).setComponent(browser.component))
            opened(); dismiss()
        } catch (_: Exception) { failure = "无法打开所选浏览器，请重新选择。" }
    }
    LaunchedEffect(state.operations, state.tunState, state.appliedApplicationMode, state.appliedPackages, captureOperation) {
        if (captureOperation.isEmpty()) return@LaunchedEffect
        val operation = state.operations.firstOrNull { it.id == captureOperation } ?: return@LaunchedEffect
        if (operation.state == "failed") { failure = failureMessage(operation.code); captureOperation = "" }
        else if (operation.state == "accepted") {
            captureOperation = ""
            selected?.let { launch(it) }
        }
    }
    FormPage("打开内网网站", dismiss, footer = { TextButton(onClick = dismiss, modifier = Modifier.fillMaxWidth()) { Text("返回") } }) {
        Text(url)
        if (failure.isNotEmpty()) Text(failure, color = androidx.compose.material3.MaterialTheme.colorScheme.error)
        if (state.points.none { it.state == "online" }) {
            Text("请先连接网关，再打开网站。")
            Button(onClick = { dismiss(); goConnect() }, modifier = Modifier.fillMaxWidth()) { Text("去连接网关") }
        }
        if (state.tunState != "running") {
            Text("内网接管尚未生效，先应用已确认的范围。")
            Button(enabled = state.ready && !state.busy && state.captureConfigured, onClick = {
                captureOperation = CoreStatus.capture(state.applicationMode, state.packages)
            }) { Text("重新应用接管") }
        }
        if (browsers.isEmpty()) Text("没有找到可用的浏览器，请先安装浏览器。")
        browsers.forEach { browser ->
            Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                Text(browser.label)
                Text(if (isCaptured(browser)) "已在当前接管范围内" else "尚未在当前接管范围内")
                Button(enabled = state.ready && !state.busy && state.points.any { it.state == "online" } && state.tunState == "running", onClick = {
                    selected = browser
                    if (isCaptured(browser)) launch(browser)
                }, modifier = Modifier.fillMaxWidth()) { Text(if (isCaptured(browser)) "使用此浏览器打开" else "选择此浏览器并调整范围") }
                HorizontalDivider()
            }
        }
        selected?.takeIf { !isCaptured(it) }?.let { browser ->
            SectionCard("调整接管范围", "将为「${browser.label}」及其共享 UID 应用启用内网访问，应用完成后打开网站。") {
                if (!scopeSynchronized) Text("接管范围有尚未生效的设置，请返回连接页处理后再调整浏览器。")
                Button(enabled = state.ready && !state.busy && scopeSynchronized && state.appliedApplicationMode in setOf("include", "exclude"), onClick = {
                    val related = currentPackages(browser)
                    if (related == null) { failure = "浏览器已变化，请返回后重新选择。"; return@Button }
                    val packages = when (state.appliedApplicationMode) {
                        "include" -> state.appliedPackages.toSet() + related
                        "exclude" -> state.appliedPackages.toSet() - related
                        else -> { failure = "当前接管范围已变化，请重新选择。"; return@Button }
                    }
                    if (packages.size > 256) { failure = "选择的应用超过 256 个包，请先调整接管范围。"; return@Button }
                    captureOperation = CoreStatus.capture(state.appliedApplicationMode, packages.toList())
                }, modifier = Modifier.fillMaxWidth()) { Text("确认调整并打开") }
            }
        }
        Text("网站是否可用还取决于网关授权和站点响应。浏览器打开动作不会验证站点可达性。")
    }
}
