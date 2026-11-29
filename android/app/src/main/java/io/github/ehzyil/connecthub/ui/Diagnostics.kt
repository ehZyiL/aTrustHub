package io.github.ehzyil.connecthub.ui

import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.ui.Modifier
import androidx.compose.foundation.clickable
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
    var detail by remember { mutableStateOf<io.github.ehzyil.connecthub.core.SafeDiagnostic?>(null) }
    val failed = state.diagnostics.count { !diagnosticSucceeded(it.code) }
    val now = System.currentTimeMillis()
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
        // The newest failure stays visible even when successes fill the window:
        // that is the record a user opens the panel for.
        val latestFailure = state.diagnostics.lastOrNull { diagnosticSeverity(it.code) == DiagnosticSeverity.FAILURE }
        if (!failuresOnly && latestFailure != null && state.diagnostics.asReversed().take(40).none { it == latestFailure }) {
            Column {
                Text("最近一次失败", style = MaterialTheme.typography.titleSmall)
                DiagnosticRow(latestFailure, now) { detail = it }
                Text(diagnosticHint(latestFailure.code), style = MaterialTheme.typography.bodySmall, color = HubColors.Muted)
            }
        }
        state.diagnostics.asReversed().filter { record ->
            (!failuresOnly || !diagnosticSucceeded(record.code)) &&
                (filter.isBlank() || record.operation.contains(filter, true) || record.code.contains(filter, true) ||
                    diagnosticOperationLabel(record.operation).contains(filter, true) ||
                    diagnosticCodeLabel(record.code).contains(filter, true))
        }.take(40).forEach { record ->
            DiagnosticRow(record, now) { detail = it }
        }
        HubButton(onClick = {
            val records = JSONArray()
            state.diagnostics.forEach { records.put(JSONObject().put("time", it.time).put("operation", it.operation).put("code", it.code)) }
            export = JSONObject().put("schema", 1).put("records", records).toString(2)
            launcher.launch("connect-hub-diagnostics.json")
        }) { Text("导出安全诊断") }
        if (exportResult.isNotEmpty()) Text(exportResult)
    }
    detail?.let { DiagnosticDetail(it) { detail = null } }
}

// DiagnosticRow keeps the panel scannable: one line per record, coloured by
// severity, tappable for the raw values and the one-line hint.
@Composable
private fun DiagnosticRow(record: io.github.ehzyil.connecthub.core.SafeDiagnostic, now: Long,
                          open: (io.github.ehzyil.connecthub.core.SafeDiagnostic) -> Unit) {
    val color = when (diagnosticSeverity(record.code)) {
        DiagnosticSeverity.SUCCESS -> HubColors.Text
        DiagnosticSeverity.TRANSIENT -> MaterialTheme.colorScheme.primary
        DiagnosticSeverity.FAILURE -> MaterialTheme.colorScheme.error
    }
    Text(
        "${diagnosticTimeLabel(record.time, now)} · ${diagnosticOperationLabel(record.operation)} · ${diagnosticCodeText(record.code)}" +
            if (diagnosticOperationLabel(record.operation) == record.operation) "（${record.operation}）" else "",
        color = color,
        modifier = Modifier.fillMaxWidth().clickable { open(record) },
    )
}

// DiagnosticDetail shows the wire values next to the localized text and can copy
// the raw record, so a report keeps the exact operation and code.
@Suppress("DEPRECATION")
@Composable
private fun DiagnosticDetail(record: io.github.ehzyil.connecthub.core.SafeDiagnostic, dismiss: () -> Unit) {
    val clipboard = androidx.compose.ui.platform.LocalClipboardManager.current
    androidx.compose.material3.AlertDialog(onDismissRequest = dismiss, title = { Text("诊断详情") },
        text = {
            Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                Text("${diagnosticOperationLabel(record.operation)}（${record.operation}）", style = MaterialTheme.typography.titleSmall)
                Text(diagnosticCodeText(record.code))
                Text("时间：" + diagnosticTimeLabel(record.time))
                Text(diagnosticHint(record.code), color = HubColors.Muted)
            }
        },
        confirmButton = {
            androidx.compose.material3.TextButton(onClick = {
                clipboard.setText(androidx.compose.ui.text.AnnotatedString(
                    diagnosticRecordText(record.time, record.operation, record.code)))
                dismiss()
            }) { Text("复制原始记录") }
        },
        dismissButton = { androidx.compose.material3.TextButton(onClick = dismiss) { Text("关闭") } })
}
