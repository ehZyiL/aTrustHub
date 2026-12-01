package io.github.ehzyil.connecthub.ui

import android.content.ContentValues
import android.content.Context
import android.os.Environment
import android.provider.MediaStore
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.material3.Checkbox
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalClipboardManager
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.unit.dp
import io.github.ehzyil.connecthub.core.AccessEvent
import io.github.ehzyil.connecthub.core.CoreSnapshot
import io.github.ehzyil.connecthub.core.CoreStatus
import io.github.ehzyil.connecthub.core.accessExport
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

internal fun accessReason(code: String): String = when (code) {
    "timeout" -> "连接超时"
    "refused" -> "目标拒绝连接"
    "unreachable" -> "目标网络不可达"
    "dns_failed" -> "DNS 解析失败"
    "dns_nxdomain" -> "DNS 返回名称不存在"
    "dns_refused" -> "DNS 拒绝解析"
    "dns_query_unsupported" -> "此 DNS 查询类型受限"
    "dns_invalid_reply" -> "DNS 响应无效"
    "mapping_expired" -> "域名映射已失效"
    "policy_blocked" -> "当前规则未授权访问"
    "gateway_offline" -> "所属接入点不可用"
    "resource_changed" -> "会话或资源已变化"
    "flow_limit" -> "并发访问已达上限"
    "ownership_conflict" -> "多个接入点的资源归属冲突"
    "unsupported" -> "当前网络路径不支持此协议"
    "invalid_target" -> "目标格式无效"
    "history_unverified" -> "分享历史归属尚未校验"
    "canceled" -> "已取消"
    else -> "连接未能建立"
}

internal fun accessHint(code: String): String = when (code) {
    "mapping_expired", "resource_changed" -> "重新打开网站以触发解析；仍失败时查看接入点状态和当前网络规则。"
    "gateway_offline" -> "查看所属接入点；离线时重新连接，再重试访问。"
    "policy_blocked", "ownership_conflict", "history_unverified" -> "查看当前网络规则与诊断，确认资源授权和归属；不要仅凭收藏关联判断出口。"
    "dns_nxdomain" -> "核对域名是否正确，并确认网关 DNS 已发布该名称。"
    "dns_query_unsupported" -> "此条表示查询类型受限，不代表网关断线。"
    "dns_refused", "dns_failed", "dns_invalid_reply" -> "检查接入点、内网域名和 DNS 配置，再重试解析。"
    "flow_limit" -> "稍后重试，或减少同时进行的连接。"
    "refused" -> "确认目标服务正在监听对应端口；重新登录 VPN 未必能解决服务拒绝。"
    "unsupported" -> "确认服务使用当前支持的 IPv4 TCP 或内网 UDP 路径。"
    else -> "核对网络、接入点和目标服务状态，再重试访问。"
}

private fun accessTarget(e: AccessEvent) = if (e.target.host.isEmpty()) "未知目标" else
    if (e.kind == "dns") "${e.target.host} · DNS" else "${e.target.host}:${e.target.port} · ${e.target.protocol.uppercase()}"
private fun accessEntry(e: AccessEvent) = when (e.entry) {
    "tun" -> "系统接管"; "browser" -> "本机浏览器"; "proxy" -> "代理入口"; "service_probe" -> "主动 TCP 检查"; else -> "未知入口"
}
private fun accessStage(stage: String) = when (stage) {
    "dns" -> "DNS 解析"; "mapping" -> "域名映射"; "policy" -> "路由判定"; "session" -> "会话检查"
    "capacity" -> "并发限额"; "tcp_established" -> "TCP 已建立"; "udp_ready" -> "UDP 通道就绪"
    "dns_complete" -> "DNS 已响应"; else -> "连接建立"
}

internal data class AccessGroup(val records: List<AccessEvent>) { val latest get() = records.first() }
internal fun accessGroups(events: List<AccessEvent>): List<AccessGroup> {
    val groups = mutableListOf<AccessGroup>()
    for (e in events.asReversed()) {
        val last = groups.lastOrNull(); val p = last?.records?.lastOrNull()
        if (p != null && p.runID == e.runID && p.target == e.target && p.errorCode == e.errorCode && p.stage == e.stage &&
            p.outcome == e.outcome && p.entry == e.entry && p.kind == e.kind && p.managed == e.managed && p.ruleID == e.ruleID &&
            p.plannedPointIDs == e.plannedPointIDs && p.actualPointID == e.actualPointID && p.networkEpoch == e.networkEpoch && p.tunEpoch == e.tunEpoch &&
            p.finishedAt - e.finishedAt in 0..30000 && p.attempts.map { Triple(it.pointID, it.generation, it.version) } == e.attempts.map { Triple(it.pointID, it.generation, it.version) }) {
            groups[groups.lastIndex] = AccessGroup(last.records + e)
        } else groups += AccessGroup(listOf(e))
    }
    return groups
}

@Composable
internal fun AccessFailureSummary(state: CoreSnapshot, open: () -> Unit) {
    if (!state.access.supported && state.access.events.isEmpty()) return
    SectionCard("业务访问", "仅记录网络解析和连接结果，不代表网页或登录结果。") {
        state.access.recentFailures().forEach { e ->
            Text("${accessTarget(e)} · ${accessReason(e.errorCode)}", color = MaterialTheme.colorScheme.error)
        }
        if (state.access.gap) Text("部分记录已被回收，当前记录不完整。", color = HubColors.Muted)
        if (state.access.code.isNotEmpty()) Text("暂时无法读取访问记录，正在重试。", color = HubColors.Muted)
        TextButton(onClick = open, modifier = Modifier.testTag("access-failures-open")) { Text("访问失败详情") }
    }
}

@Suppress("DEPRECATION")
@Composable
internal fun AccessFailuresPage(state: CoreSnapshot, dismiss: () -> Unit, point: (String) -> Unit,
                                reconnect: (String) -> Unit, rules: (String) -> Unit) {
    val clipboard = LocalClipboardManager.current
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    var recovered by remember { mutableStateOf(false) }
    var managedOnly by remember { mutableStateOf(true) }
    var includeTargets by remember { mutableStateOf(false) }
    var selected by remember { mutableStateOf<AccessGroup?>(null) }
    var visible by remember { mutableStateOf(32) }
    var result by remember { mutableStateOf("") }
    var writing by remember { mutableStateOf(false) }
    var clearID by remember { mutableStateOf("") }
    val clear = state.operations.firstOrNull { it.id == clearID }
    val events = state.access.events.filter { (!managedOnly || it.managed) && it.outcome == if (recovered) "recovered" else "failure" }
    val groups = accessGroups(events)
    FormPage("访问失败详情", dismiss, footer = {
        Column {
            Row {
                Checkbox(includeTargets, { includeTargets = it }, modifier = Modifier.testTag("access-include-targets"))
                Text("包含目标域名与地址（用于排障）")
            }
            Row {
                TextButton(enabled = events.isNotEmpty() && !writing, onClick = {
                    clipboard.setText(AnnotatedString(accessExport(events, includeTargets))); result = "已复制所选记录"
                }, modifier = Modifier.testTag("access-copy")) { Text("复制记录") }
                TextButton(enabled = events.isNotEmpty() && !writing, onClick = {
                    val payload = accessExport(events, includeTargets)
                    writing = true
                    scope.launch {
                        result = withContext(Dispatchers.IO) {
                            runCatching { saveAccessEvents(context, payload) }.getOrElse { "导出失败，请稍后重试。" }
                        }
                        writing = false
                    }
                }, modifier = Modifier.testTag("access-export")) { Text("导出到下载目录") }
                TextButton(enabled = state.ready && state.access.ready && !state.busy, onClick = {
                    selected = null; clearID = CoreStatus.clearAccess()
                }) { Text("清空") }
            }
            if (result.isNotEmpty()) Text(result, style = MaterialTheme.typography.bodySmall)
            if (clear?.state == "failed") Text("清空失败，请等记录刷新后重试。", color = MaterialTheme.colorScheme.error)
        }
    }) {
        Text("记录只在内存保留。DNS 与每次拨号分别记一条；不包含完整 URL、HTTP 状态、TLS 结果或应用包名。默认复制与导出去除目标和接入点名称。", color = HubColors.Muted)
        if (!state.access.supported) Text("当前核心未提供业务记录能力；以下仅为已读取的历史记录。")
        else if (!state.access.ready) Text("正在等待当前核心的访问记录。")
        if (state.access.gap) Text("部分记录已被回收，存在记录缺口。", color = HubColors.Warning)
        Row {
            TextButton(onClick = { recovered = false; visible = 32 }) { Text(if (!recovered) "✓ 最终失败" else "最终失败") }
            TextButton(onClick = { recovered = true; visible = 32 }) { Text(if (recovered) "✓ 切换后成功" else "切换后成功") }
        }
        Row {
            Checkbox(managedOnly, { managedOnly = it; visible = 32 })
            Text("仅受管访问")
        }
        if (groups.isEmpty()) Text("没有匹配记录；这不证明此前的访问全部成功。", color = HubColors.Muted)
        for (group in groups.take(visible)) {
            val e = group.latest
            TextButton(onClick = { selected = group }, modifier = Modifier.fillMaxWidth().testTag("access-event-${e.eventID}")) {
                Column(Modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                    Text(accessTarget(e))
                    Text((if (e.outcome == "recovered") "切换出口后${accessStage(e.stage)}" else accessReason(e.errorCode)) +
                        if (group.records.size > 1) " ×${group.records.size}" else "",
                        color = if (e.outcome == "recovered") HubColors.Warning else MaterialTheme.colorScheme.error)
                    Text("${diagnosticTimeLabel(e.finishedAt)} · ${accessEntry(e)}" + if (!state.access.ready || e.runID != state.access.runID) " · 上次连接" else "")
                }
            }
        }
        if (groups.size > visible) TextButton(onClick = { visible += 32 }) { Text("更多记录") }
    }
    selected?.let { group ->
        val e = group.latest
        // Clearing cannot leave an obsolete detail pretending to be retained history.
        if (state.access.events.any { it.eventID == e.eventID }) {
            FormPage("访问详情", { selected = null }, footer = {
                TextButton(onClick = { clipboard.setText(AnnotatedString(accessExport(group.records, includeTargets))) }) {
                    Text(if (includeTargets) "复制详情（含目标）" else "复制详情（去除目标）")
                }
            }) {
                Text(accessTarget(e), style = MaterialTheme.typography.titleMedium)
                Text(if (e.outcome == "recovered") "切换出口后${accessStage(e.stage)}" else accessReason(e.errorCode),
                    color = if (e.outcome == "recovered") HubColors.Warning else MaterialTheme.colorScheme.error)
                Text("${diagnosticTimeLabel(e.finishedAt)} · ${e.elapsedMS} 毫秒 · ${accessEntry(e)}")
                if (!state.access.ready || e.runID != state.access.runID) Text("上次连接的记录；下方操作使用当前接入点状态。", color = HubColors.Muted)
                Text(if (e.outcome == "recovered") "连接阶段已恢复；UDP 就绪不代表收到业务应答，TCP 建立也不代表网页或登录成功。" else accessHint(e.errorCode))
                if (group.records.size > 1) Text("共 ${group.records.size} 次；最早 ${diagnosticTimeLabel(group.records.last().finishedAt)}")
                Text("阶段：${accessStage(e.stage)} · 结果码：${e.errorCode.ifEmpty { "无" }}")
                Text("规则：${e.ruleID.ifEmpty { "未提供" }}")
                Text("计划出口：${e.plannedPointIDs.joinToString().ifEmpty { "原网络或未知" }}")
                Text("实际出口：${e.actualPointID.ifEmpty { "未确认接入点出口" }}")
                Text("网络代次 ${e.networkEpoch} · TUN 代次 ${e.tunEpoch}")
                for ((i, a) in e.attempts.withIndex()) {
                    Text("尝试 ${i + 1}：${a.pointID.ifEmpty { "原网络" }} · ${a.elapsedMS} 毫秒 · " + if (a.outcome == "success") "此阶段完成" else accessReason(a.errorCode))
                    Text("会话 ${a.generation} · 资源 ${a.version.ifEmpty { "未提供" }}", style = MaterialTheme.typography.bodySmall)
                }
                if (e.omitted) Text("总尝试 ${e.attemptCount}；部分摘要因容量限制省略。")
                val ids = (e.plannedPointIDs + e.attempts.map { it.pointID } + e.actualPointID).filter { it.isNotEmpty() }.distinct()
                for (id in ids) {
                    val current = state.points.firstOrNull { it.id == id }
                    if (current == null) Text("接入点 $id 当前不存在；历史记录保留。")
                    else Column {
                        Text("当前接入点：${current.name} · ${current.state}")
                        Row {
                            TextButton(enabled = state.ready, onClick = { selected = null; point(id) }) { Text("查看接入点") }
                            if (current.state in setOf("offline", "error")) TextButton(enabled = state.ready && !state.busy, onClick = {
                                selected = null; reconnect(id)
                            }) { Text("重新连接") }
                        }
                        TextButton(enabled = state.ready && !state.busy, onClick = { selected = null; rules(id) }) { Text("网络规则与诊断") }
                    }
                }
                Text("没有可靠的服务 ID，不能用当前同名服务解释历史失败。可返回内网服务，选择当前服务执行 TCP 检查。", color = HubColors.Muted)
            }
        }
    }
}

private fun saveAccessEvents(context: Context, json: String): String {
    val name = "connect-hub-access-${System.currentTimeMillis()}.json"
    val values = ContentValues().apply {
        put(MediaStore.Downloads.DISPLAY_NAME, name); put(MediaStore.Downloads.MIME_TYPE, "application/json")
        put(MediaStore.Downloads.RELATIVE_PATH, Environment.DIRECTORY_DOWNLOADS + "/ConnectHub"); put(MediaStore.Downloads.IS_PENDING, 1)
    }
    val resolver = context.contentResolver
    val uri = resolver.insert(MediaStore.Downloads.EXTERNAL_CONTENT_URI, values) ?: error("export_failed")
    try {
        resolver.openOutputStream(uri)?.use { it.write(json.toByteArray(Charsets.UTF_8)) } ?: error("export_failed")
        values.clear(); values.put(MediaStore.Downloads.IS_PENDING, 0)
        check(resolver.update(uri, values, null, null) > 0)
    } catch (failure: Throwable) {
        runCatching { resolver.delete(uri, null, null) }
        throw failure
    }
    return "已导出到 下载/ConnectHub/$name"
}
