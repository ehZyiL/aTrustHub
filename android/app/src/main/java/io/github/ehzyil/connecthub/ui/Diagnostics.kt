package io.github.ehzyil.connecthub.ui

import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.ui.Modifier
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.unit.dp
import io.github.ehzyil.connecthub.core.CoreSnapshot
import io.github.ehzyil.connecthub.core.CoreStatus
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import org.json.JSONArray
import org.json.JSONObject

@Composable
internal fun RoutePreview(state: CoreSnapshot, enabled: Boolean) {
    var address by remember { mutableStateOf("") }
    var network by remember { mutableStateOf("tcp") }
    Text("资源路由预览")
    Row {
        for (kind in listOf("tcp", "udp", "dns")) TextButton(enabled = enabled, onClick = { network = kind }) { Text(if (network == kind) "✓ $kind" else kind) }
    }
    OutlinedTextField(address, { address = it.take(512) }, modifier = Modifier.fillMaxWidth(), label = { Text(if (network == "dns") "域名" else "主机:端口") }, enabled = enabled)
    HubButton(enabled = enabled && address.isNotBlank(), onClick = { CoreStatus.preview(network, address.trim()) }) { Text("查询归属与冲突") }
    if (state.preview.isNotEmpty()) Text(state.preview)
}

@Composable
internal fun DiagnosticPanel(state: CoreSnapshot) {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    var expanded by remember { mutableStateOf(false) }
    var filter by remember { mutableStateOf("") }
    var failuresOnly by remember { mutableStateOf(false) }
    var exportResult by remember { mutableStateOf("") }
    var export by remember { mutableStateOf("") }
    val launcher = rememberLauncherForActivityResult(ActivityResultContracts.CreateDocument("application/json")) { uri ->
        if (uri != null) scope.launch(Dispatchers.IO) {
            val succeeded = runCatching {
                context.contentResolver.openOutputStream(uri, "wt")?.use { it.write(export.toByteArray(Charsets.UTF_8)) }
                    ?: error("export_failed")
            }.isSuccess
            exportResult = if (succeeded) "诊断已导出" else "导出失败"
            export = ""
        }
    }
    val failed = state.diagnostics.count { !diagnosticSucceeded(it.code) }
    TextButton(onClick = { expanded = !expanded }) {
        Text("诊断记录 · ${state.diagnostics.size}/200" + if (failed > 0) "（失败 $failed）" else "")
    }
    if (!expanded) return
    Column(verticalArrangement = Arrangement.spacedBy(12.dp)) {
        Text("仅记录操作名与稳定结果码；不包含原始协议日志、认证材料、配置、账号或资源。界面显示中文说明，导出文件保留原始操作名与结果码。")
        OutlinedTextField(filter, { filter = it.take(128) }, modifier = Modifier.fillMaxWidth(), label = { Text("过滤中文说明、操作名或结果码") })
        Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            TextButton(onClick = { failuresOnly = false }) { Text(if (!failuresOnly) "✓ 全部" else "全部") }
            TextButton(onClick = { failuresOnly = true }) { Text(if (failuresOnly) "✓ 仅失败" else "仅失败") }
        }
        state.diagnostics.asReversed().filter { record ->
            (!failuresOnly || !diagnosticSucceeded(record.code)) &&
                (filter.isBlank() || record.operation.contains(filter, true) || record.code.contains(filter, true) ||
                    diagnosticOperationLabel(record.operation).contains(filter, true) ||
                    diagnosticCodeLabel(record.code).contains(filter, true))
        }.take(40).forEach { record ->
            val succeeded = diagnosticSucceeded(record.code)
            Text(
                "${diagnosticTimeLabel(record.time)} · ${diagnosticOperationLabel(record.operation)} · ${diagnosticCodeText(record.code)}" +
                    if (diagnosticOperationLabel(record.operation) == record.operation) "（$record.operation）" else "",
                color = if (succeeded) HubColors.Text else MaterialTheme.colorScheme.error,
            )
        }
        HubButton(onClick = {
            val records = JSONArray()
            state.diagnostics.forEach { records.put(JSONObject().put("time", it.time).put("operation", it.operation).put("code", it.code)) }
            export = JSONObject().put("schema", 1).put("records", records).toString(2)
            launcher.launch("connect-hub-diagnostics.json")
        }) { Text("导出安全诊断") }
        if (exportResult.isNotEmpty()) Text(exportResult)
    }
}
