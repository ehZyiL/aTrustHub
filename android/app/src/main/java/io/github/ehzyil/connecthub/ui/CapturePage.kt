package io.github.ehzyil.connecthub.ui

import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material3.FilterChip
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import io.github.ehzyil.connecthub.core.CoreSnapshot
import io.github.ehzyil.connecthub.core.CoreStatus

@Composable
internal fun CapturePage(state: CoreSnapshot, enabled: Boolean, dismiss: () -> Unit) {
    var mode by rememberSaveable { mutableStateOf(state.applicationMode) }
    var packages by rememberSaveable { mutableStateOf(state.packages.toList()) }
    var picking by rememberSaveable { mutableStateOf(false) }
    var operation by rememberSaveable { mutableStateOf("") }
    val result = state.operations.firstOrNull { it.id == operation }
    val dirty = !state.captureConfigured || mode != state.applicationMode || (if (mode == "all") emptySet() else packages.toSet()) != state.packages.toSet()
    FormPage("接管哪些手机应用", dismiss, footer = {
        HubButton(onClick = { operation = CoreStatus.capture(mode, if (mode == "all") emptyList() else packages.toList()) },
            enabled = enabled && (mode != "include" || packages.isNotEmpty()), modifier = Modifier.fillMaxWidth()) {
            Text(if (result?.state == "pending") "正在应用…" else if (dirty) "应用更改" else "应用接管设置")
        }
    }) {
        Text(captureStateLabel(state.tunState), style = MaterialTheme.typography.titleLarge)
        if (state.appliedApplicationMode.isNotEmpty()) Text("实际范围：${captureScopeLabel(state.appliedApplicationMode, state.appliedPackages.size)}")
        if (dirty) Text("有尚未应用的更改", color = MaterialTheme.colorScheme.primary)
        if (result?.state == "failed") Text(failureMessage(result.code), color = MaterialTheme.colorScheme.error)
        if (result?.state == "accepted" && state.tunState == "running") Text("接管设置已生效")
        if (state.tunFailure.isNotEmpty()) Text(failureMessage(state.tunFailure), color = MaterialTheme.colorScheme.error)
        SectionCard("应用范围", "对所有已连接的网关共同生效。") {
            listOf("all" to "全部应用", "include" to "仅选择的应用", "exclude" to "排除选择的应用").forEach { (value, label) ->
                FilterChip(mode == value, { mode = value }, { Text(label) }, enabled = enabled, modifier = Modifier.fillMaxWidth(), shape = CircleShape)
            }
            if (mode != "all") HubButton(onClick = { picking = true }, enabled = enabled,
                modifier = Modifier.fillMaxWidth()) { Text("选择手机应用 · ${packages.size} 个包") }
        }
        Text("仅选择模式至少需要一个应用；共享 UID 的应用一起生效。当前支持 IPv4 和 DNS，公网 UDP 暂不支持。",
            style = MaterialTheme.typography.bodySmall, color = HubColors.Muted)
    }
    if (picking) ApplicationPicker(packages.toSet(), { packages = it.toList() }, { picking = false })
}
