package io.github.ehzyil.connecthub.ui

import android.content.ContentValues
import android.content.Context
import android.os.Environment
import android.provider.MediaStore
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
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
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
    // The list is a page, not an inline expansion: Settings stays short and the
    // records get the full dialog height and their own scroll.
    var open by rememberSaveable { mutableStateOf(false) }
    val failed = state.diagnostics.count { diagnosticSeverity(it.code) == DiagnosticSeverity.FAILURE }
    TextButton(onClick = { open = true }, modifier = Modifier.testTag("diagnostics-open")) {
        Text("诊断记录 · ${state.diagnostics.size}/200" + if (failed > 0) "（失败 $failed）" else "")
    }
    if (open) DiagnosticPage(state) { open = false }
}

@Composable
private fun DiagnosticPage(state: CoreSnapshot, dismiss: () -> Unit) {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    var filter by remember { mutableStateOf("") }
    var failuresOnly by remember { mutableStateOf(false) }
    var exportResult by remember { mutableStateOf("") }
    var export by remember { mutableStateOf("") }
    var detail by remember { mutableStateOf<DiagnosticGroup?>(null) }
    // The picker stays as a fallback for devices whose Downloads collection is
    // unavailable; the primary action writes straight to 下载/ConnectHub/.
    val launcher = rememberLauncherForActivityResult(ActivityResultContracts.CreateDocument("application/json")) { uri ->
        if (uri != null) scope.launch(Dispatchers.IO) {
            val succeeded = runCatching {
                context.contentResolver.openOutputStream(uri, "wt")?.use { it.write(export.toByteArray(Charsets.UTF_8)) }
                    ?: error("export_failed")
            }.isSuccess
            exportResult = if (succeeded) "诊断已导出到你选择的文件" else "导出失败"
            export = ""
        }
    }
    val now = System.currentTimeMillis()
    val filtered = state.diagnostics.asReversed().filter { record ->
        (!failuresOnly || !diagnosticSucceeded(record.code)) &&
            (filter.isBlank() || record.operation.contains(filter, true) || record.code.contains(filter, true) ||
                diagnosticOperationLabel(record.operation).contains(filter, true) ||
                diagnosticCodeLabel(record.code).contains(filter, true))
    }
    val groups = diagnosticGroups(filtered).take(40)
    FormPage("诊断记录", dismiss, footer = {
        Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
            HubButton(onClick = {
                val json = diagnosticExportJson(state.diagnostics)
                scope.launch(Dispatchers.IO) {
                    exportResult = runCatching { saveDiagnosticsToDownloads(context, json) }
                        .getOrElse { "导出失败：${it.message ?: "unknown"}" }
                }
            }, modifier = Modifier.fillMaxWidth().testTag("diagnostics-export-downloads")) { Text("导出到下载目录") }
            TextButton(onClick = {
                export = diagnosticExportJson(state.diagnostics)
                launcher.launch("connect-hub-diagnostics.json")
            }) { Text("另存为…") }
            if (exportResult.isNotEmpty()) Text(exportResult, style = MaterialTheme.typography.bodySmall)
        }
    }) {
        Text("仅记录操作名与稳定结果码；不包含原始协议日志、认证材料、配置、账号或资源。界面按操作与结果码聚合，导出文件保留逐条原始记录。",
            style = MaterialTheme.typography.bodyMedium, color = HubColors.Muted)
        OutlinedTextField(filter, { filter = it.take(128) }, modifier = Modifier.fillMaxWidth().testTag("diagnostics-filter"),
            label = { Text("过滤中文说明、操作名或结果码") })
        Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            TextButton(onClick = { failuresOnly = false }) { Text(if (!failuresOnly) "✓ 全部" else "全部") }
            TextButton(onClick = { failuresOnly = true }) { Text(if (failuresOnly) "✓ 仅失败" else "仅失败") }
        }
        // The newest failure stays visible even when it fell out of the window.
        val latestFailure = state.diagnostics.lastOrNull { diagnosticSeverity(it.code) == DiagnosticSeverity.FAILURE }
        val failureVisible = latestFailure != null && groups.any { it.operation == latestFailure.operation && it.code == latestFailure.code }
        if (!failuresOnly && latestFailure != null && !failureVisible) {
            Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                Text("最近一次失败", style = MaterialTheme.typography.titleSmall)
                DiagnosticRow(DiagnosticGroup(latestFailure.operation, latestFailure.code, 1, latestFailure, latestFailure), now) { detail = it }
                Text(diagnosticHint(latestFailure.code), style = MaterialTheme.typography.bodySmall, color = HubColors.Muted)
            }
        }
        if (groups.isEmpty()) Text("没有匹配的诊断记录。", color = HubColors.Muted)
        groups.forEach { group -> DiagnosticRow(group, now) { detail = it } }
        detail?.let { DiagnosticDetail(it, state.diagnostics) { detail = null } }
    }
}

// saveDiagnosticsToDownloads writes through MediaStore so the file lands in the
// public Downloads collection without any storage permission (API 29+).
private fun saveDiagnosticsToDownloads(context: Context, json: String): String {
    val name = "connect-hub-diagnostics-" +
        java.time.format.DateTimeFormatter.ofPattern("yyyyMMdd-HHmmss").format(java.time.LocalDateTime.now()) + ".json"
    val values = ContentValues().apply {
        put(MediaStore.Downloads.DISPLAY_NAME, name)
        put(MediaStore.Downloads.MIME_TYPE, "application/json")
        put(MediaStore.Downloads.RELATIVE_PATH, Environment.DIRECTORY_DOWNLOADS + "/ConnectHub")
        put(MediaStore.Downloads.IS_PENDING, 1)
    }
    val resolver = context.contentResolver
    val uri = resolver.insert(MediaStore.Downloads.EXTERNAL_CONTENT_URI, values)
        ?: throw IllegalStateException("没有可用的下载目录")
    try {
        resolver.openOutputStream(uri)?.use { it.write(json.toByteArray(Charsets.UTF_8)) }
            ?: throw IllegalStateException("无法写入下载目录")
    } finally {
        values.clear()
        values.put(MediaStore.Downloads.IS_PENDING, 0)
        resolver.update(uri, values, null, null)
    }
    return "已导出到 下载/ConnectHub/$name"
}

// diagnosticExportJson is the raw, loss-free payload: one record per attempt.
private fun diagnosticExportJson(records: List<io.github.ehzyil.connecthub.core.SafeDiagnostic>): String {
    val array = JSONArray()
    records.forEach { array.put(JSONObject().put("time", it.time).put("operation", it.operation).put("code", it.code)) }
    return JSONObject().put("schema", 1).put("records", array).toString(2)
}

// DiagnosticRow keeps the panel scannable: one line per record, coloured by
// severity, tappable for the raw values and the one-line hint.
@Composable
private fun DiagnosticRow(group: DiagnosticGroup, now: Long, open: (DiagnosticGroup) -> Unit) {
    val color = when (diagnosticSeverity(group.code)) {
        DiagnosticSeverity.SUCCESS -> HubColors.Text
        DiagnosticSeverity.TRANSIENT -> HubColors.Warning
        DiagnosticSeverity.FAILURE -> MaterialTheme.colorScheme.error
    }
    val count = if (group.count > 1) " ×${group.count}" else ""
    val rawOperation = if (diagnosticOperationLabel(group.operation) == group.operation) "（${group.operation}）" else ""
    Text(
        diagnosticSeverityMark(group.code) +
            "${diagnosticTimeLabel(group.latest.time, now)} · ${diagnosticOperationLabel(group.operation)} · ${diagnosticCodeText(group.code)}$count$rawOperation",
        color = color,
        modifier = Modifier.fillMaxWidth().clickable { open(group) },
    )
}

// DiagnosticDetail shows the wire values next to the localized text and can copy
// the raw record, so a report keeps the exact operation and code.
@Suppress("DEPRECATION")
@Composable
private fun DiagnosticDetail(group: DiagnosticGroup,
                             records: List<io.github.ehzyil.connecthub.core.SafeDiagnostic>,
                             dismiss: () -> Unit) {
    val clipboard = androidx.compose.ui.platform.LocalClipboardManager.current
    val whenLabel = if (group.count > 1) {
        "时间：${diagnosticTimeLabel(group.latest.time)}（共 ${group.count} 次，最早 ${diagnosticTimeLabel(group.earliest.time)}）"
    } else {
        "时间：" + diagnosticTimeLabel(group.latest.time)
    }
    androidx.compose.material3.AlertDialog(onDismissRequest = dismiss, title = { Text("诊断详情") },
        text = {
            Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                Text("${diagnosticOperationLabel(group.operation)}（${group.operation}）", style = MaterialTheme.typography.titleSmall)
                Text(diagnosticCodeText(group.code))
                Text(whenLabel)
                Text(diagnosticHint(group.code), color = HubColors.Muted)
            }
        },
        confirmButton = {
            androidx.compose.material3.TextButton(onClick = {
                clipboard.setText(androidx.compose.ui.text.AnnotatedString(diagnosticGroupCopyText(group, records)))
                dismiss()
            }) { Text(if (group.count > 1) "复制 ${group.count} 条原始记录" else "复制原始记录") }
        },
        dismissButton = { androidx.compose.material3.TextButton(onClick = dismiss) { Text("关闭") } })
}
