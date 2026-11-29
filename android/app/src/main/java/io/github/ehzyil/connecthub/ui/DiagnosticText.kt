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
