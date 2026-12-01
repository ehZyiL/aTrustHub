package io.github.ehzyil.connecthub.ui

import java.time.Instant
import java.time.ZoneId
import java.time.format.DateTimeFormatter

// Diagnostic records are meant to be readable without losing the wire values:
// the panel shows a Chinese label and keeps the raw operation/code available in
// parentheses, while the exported file stays exactly the raw record.

internal fun diagnosticOperationLabel(operation: String): String = when (operation) {
    "point.connect" -> "连接接入点"
    "point.disconnect" -> "断开接入点"
    "point.logout" -> "登出接入点"
    "point.save" -> "保存接入点"
    "point.delete" -> "删除接入点"
    "auth.get" -> "读取认证挑战"
    "auth.answer" -> "提交认证"
    "auth.cancel" -> "取消认证"
    "vpn.capture", "vpn.capture.automatic" -> "应用接管"
    "vpn.prepare" -> "准备接管计划"
    "vpn.commit", "vpn.attach" -> "提交接管"
    "vpn.abort" -> "撤销接管"
    "resources.page" -> "读取网关资源"
    "service.probe" -> "检查服务连接"
    "route.preview" -> "路由预览"
    "gateway.inspect" -> "读取网关证书"
    "config.update" -> "保存配置"
    "library.mutate" -> "保存收藏与常用资料"
    "library.retry" -> "重试读取资料"
    "core.recovery" -> "核心恢复"
    "platform.probe" -> "平台探针"
    "share.enable" -> "开启分享"
    "share.pause" -> "暂停分享"
    "share.resume" -> "恢复分享"
    "share.disable" -> "关闭分享"
    "share.code" -> "读取分享口令"
    "share.retry" -> "重试分享"
    "share.pair" -> "分享配对"
    "share.pair.list" -> "刷新配对列表"
    "share.discovery.update" -> "保存发现设置"
    "share.discovery.retry" -> "重试保存发现设置"
    "share.candidates" -> "上报局域网快照"
    "relay.parse" -> "解析分享口令"
    "relay.import" -> "导入分享"
    "relay.browse.start" -> "搜索同事分享"
    "relay.browse.stop" -> "停止搜索"
    "relay.pair.start" -> "发起配对"
    "relay.pair.finish" -> "完成配对"
    "relay.pair.ack" -> "确认配对"
    "relay.pair.cancel" -> "取消配对"
    else -> operation
}

internal fun diagnosticCodeLabel(code: String): String = when (code) {
    "" -> "无结果码"
    "accepted", "completed" -> "已完成"
    "pending" -> "处理中"
    "failed" -> "已失败"
    "stale" -> "状态已更新"
    "conflict" -> "配置冲突"
    "library_conflict" -> "资料已更新"
    "library_version", "library_unsupported" -> "资料格式需要升级"
    "library_invalid" -> "资料格式无效"
    "library_unavailable" -> "资料暂不可用"
    "library_limit" -> "资料容量已满"
    "library_not_found", "library_deleted" -> "关联资料已删除"
    "busy" -> "忙，稍后重试"
    "timeout" -> "超时"
    "canceled" -> "已取消"
    "not_found" -> "未找到"
    "unsupported" -> "不受支持"
    "operation_failed" -> "操作失败"
    "action_required" -> "需要处理"
    "network_transient" -> "网络暂时不可用"
    "invalid_request" -> "请求不合法"
    "invalid_code" -> "分享口令无效"
    "already_paired" -> "已配对（口令不能覆盖）"
    "not_running" -> "分享尚未运行"
    "not_retryable" -> "当前失败不可重试"
    "resume_required" -> "需要手动恢复"
    "lan_unavailable" -> "没有可用的局域网"
    "lan_changed" -> "局域网已变化"
    "discovery_persist" -> "发现设置保存失败"
    "multicast_permission", "multicast_unavailable" -> "组播锁不可用"
    "secrets" -> "本地分享密钥未删除"
    "not_persisted" -> "未能保存"
    "storage_unavailable" -> "存储不可用"
    "storage_locked" -> "存储已锁定"
    "storage_corrupt" -> "存储内容损坏"
    "storage_key_invalidated" -> "设备密钥已失效"
    "browse_failed" -> "搜索分享失败"
    "pair_rejected" -> "配对请求被拒绝"
    "pair_ack_failed" -> "配对回执未送达"
    "core_stopped", "core_unavailable" -> "连接服务已停止"
    else -> code
}

// diagnosticCodeText appends the raw code in parentheses when a label exists, so
// a screenshot or a support thread still carries the wire value.
internal fun diagnosticCodeText(code: String): String {
    val label = diagnosticCodeLabel(code)
    return if (label == code) code else "$label（$code）"
}

internal fun diagnosticSucceeded(code: String): Boolean = code in setOf("", "accepted", "completed", "pending")

// DiagnosticSeverity separates a real failure from a self-healing race so the
// panel can colour them differently: a "stale" answer that resolves on the next
// snapshot is not the same problem as a rejected login.
internal enum class DiagnosticSeverity { SUCCESS, TRANSIENT, FAILURE }

internal fun diagnosticSeverity(code: String): DiagnosticSeverity = when {
    diagnosticSucceeded(code) -> DiagnosticSeverity.SUCCESS
    code in setOf("stale", "busy", "timeout", "canceled", "network_transient") -> DiagnosticSeverity.TRANSIENT
    else -> DiagnosticSeverity.FAILURE
}

// diagnosticSeverityMark makes the level visible without relying on colour.
internal fun diagnosticSeverityMark(code: String): String = when (diagnosticSeverity(code)) {
    DiagnosticSeverity.SUCCESS -> ""
    DiagnosticSeverity.TRANSIENT -> "⚠ "
    DiagnosticSeverity.FAILURE -> "✕ "
}

// diagnosticHint is the one sentence the detail dialog offers: what the code
// means and what the user can actually do about it.
internal fun diagnosticHint(code: String): String = when (code) {
    "stale" -> "配置在操作过程中更新了；下一次快照会自动使用新版本，通常无需处理。"
    "busy" -> "核心正在处理其他命令；稍后重试即可。"
    "timeout" -> "等待核心响应超时；确认连接服务仍在运行后重试。"
    "canceled" -> "操作被取消（可能是页面退出或核心重启）。"
    "network_transient" -> "系统报告网络暂时不可用；检查 Wi-Fi 或移动网络后重试。"
    "action_required" -> "需要处理：多为网关认证、证书或凭据问题，请查看接入点提示。"
    "invalid_request" -> "请求参数不合法；若来自页面操作，请记录操作名并反馈。"
    "invalid_code" -> "分享口令不完整或已失效；请重新复制当前口令。"
    "already_paired" -> "该分享已通过配对添加；如要改用口令导入，请先删除原节点。"
    "secrets" -> "分享身份已关闭，但本地密钥未删除；可在关闭后的提示处重试。"
    "resume_required" -> "分享因应用重启或换网被暂停；请在分享页手动恢复。"
    "lan_unavailable" -> "没有可用的局域网地址；确认 Wi-Fi 或以太网已连接。"
    "lan_changed" -> "局域网地址已变化；需要关闭分享后重新开启并重新分发口令。"
    "discovery_persist" -> "发现已停止，但偏好保存失败；可以在分享页重试保存。"
    "pair_rejected" -> "对方拒绝了配对，或邀请码已过期、被取消。"
    "pair_ack_failed" -> "配对凭据已保存，但回执未送达；可以直接尝试连接。"
    "browse_failed" -> "搜索分享失败；检查 Wi-Fi 权限与是否在同一局域网。"
    "not_running" -> "分享尚未运行，口令在真实监听建立前不可用。"
    "not_retryable" -> "当前失败不能自动重试；请按提示重新开启或关闭分享。"
    "not_found" -> "对象不存在（接入点或会话可能已被删除）。"
    "unsupported" -> "当前核心不支持该操作；请安装完整构建版本。"
    "conflict" -> "配置已被其他操作修改；界面会重新加载后再试。"
    "not_persisted" -> "未能写入本机存储；检查存储空间与解锁状态后重试。"
    "storage_locked" -> "设备已锁定，凭据不可读；解锁后重试。"
    "storage_key_invalidated" -> "设备密钥已失效；需在编辑接入点中重置失效凭据。"
    "accepted", "completed", "pending", "" -> "记录用于追踪操作时序，无需处理。"
    else -> "没有针对该结果码的建议；可导出诊断并附上操作名与结果码。"
}

// DiagnosticGroup collapses repeated (operation, code) pairs so a retry loop does
// not fill the panel. The newest member provides the timestamp; the count and the
// first occurrence stay available in the detail dialog.
internal data class DiagnosticGroup(
    val operation: String, val code: String, val count: Int,
    val latest: io.github.ehzyil.connecthub.core.SafeDiagnostic,
    val earliest: io.github.ehzyil.connecthub.core.SafeDiagnostic,
)

// diagnosticGroups groups newest-first input and returns groups in the order of
// their newest member, so the list stays chronological.
internal fun diagnosticGroups(records: List<io.github.ehzyil.connecthub.core.SafeDiagnostic>): List<DiagnosticGroup> {
    val grouped = LinkedHashMap<Pair<String, String>, MutableList<io.github.ehzyil.connecthub.core.SafeDiagnostic>>()
    records.forEach { record -> grouped.getOrPut(record.operation to record.code) { mutableListOf() }.add(record) }
    return grouped.map { (key, members) ->
        val byTime = members.sortedByDescending { it.time }
        DiagnosticGroup(key.first, key.second, members.size, byTime.first(), byTime.last())
    }
}

// diagnosticGroupCopyText copies every raw line of a group, so a report still
// carries each attempt even though the panel shows one row.
internal fun diagnosticGroupCopyText(group: DiagnosticGroup, records: List<io.github.ehzyil.connecthub.core.SafeDiagnostic>): String =
    records.filter { it.operation == group.operation && it.code == group.code }
        .sortedBy { it.time }
        .joinToString("\n") { diagnosticRecordText(it.time, it.operation, it.code) }

// diagnosticRecordText is the raw line used by "copy this record": operation and
// code stay exactly as recorded so a report can be matched against the code.
internal fun diagnosticRecordText(millis: Long, operation: String, code: String): String =
    "$millis · $operation · $code"

private val dayFormat = DateTimeFormatter.ofPattern("HH:mm:ss")
private val dateFormat = DateTimeFormatter.ofPattern("MM-dd HH:mm:ss")

// diagnosticTimeLabel renders a record's timestamp: the time alone for today,
// the date too for older records.
internal fun diagnosticTimeLabel(millis: Long, now: Long = System.currentTimeMillis(),
                                 zone: ZoneId = ZoneId.systemDefault()): String {
    val instant = Instant.ofEpochMilli(millis).atZone(zone)
    val today = Instant.ofEpochMilli(now).atZone(zone).toLocalDate()
    val formatter = if (instant.toLocalDate() == today) dayFormat else dateFormat
    return formatter.format(instant)
}
