package io.github.ehzyil.connecthub.ui

import io.github.ehzyil.connecthub.core.CoreSnapshot
import io.github.ehzyil.connecthub.core.PointStatus

private val gatewayAuthenticationFailure = Regex("gateway_auth_rejected_([0-9]{1,8})")

internal fun gatewayAuthenticationCode(code: String): String? = gatewayAuthenticationFailure.matchEntire(code)?.groupValues?.get(1)

internal fun isCredentialFailure(code: String): Boolean = gatewayAuthenticationCode(code) != null ||
    code in setOf("action_required", "authentication_failed", "auth_failed", "invalid_credentials", "no_credentials", "credentials_required")

internal fun failureMessage(code: String): String = when (code) {
    "" -> ""
    "busy" -> "操作正在处理中，请稍后重试。"
    "stale", "scope_mismatch" -> "连接信息已更新，请重试当前操作。"
    "permission_revoked", "vpn_permission_required" -> "尚未取得 VPN 授权，请重新允许连接。"
    "network_unavailable", "underlay_unavailable", "network_changed" -> "当前网络不可用或已变化，请检查 Wi-Fi 或移动网络后重试。"
    "storage_locked" -> "请解锁手机后重试读取登录信息。"
    "storage_key_invalidated" -> "接入点已保留，但设备密钥已失效。请在编辑接入点中确认重置失效凭据，再输入并保存密码。"
    "storage_corrupt" -> "保存的登录信息无法读取，请重新登录。"
    "not_persisted", "storage_unavailable" -> "登录信息未能保存到设备，请检查存储设置后重试。"
    "no_credentials", "credentials_required", "not_found" -> "缺少可用的登录信息，请补充账号或密码。"
    "authentication_failed", "auth_failed", "invalid_credentials" -> "身份验证未通过，请检查登录信息后重试。"
    "action_required" -> "连接需要处理。请在编辑接入点中检查登录信息，再重试连接。"
    "gateway_certificate" -> "网关证书校验失败。请核对证书指纹后再连接。"
    "receipt_missing", "receipt_invalid", "native_missing", "native_checksum" -> "安装包的连接组件缺失或校验失败，请安装完整构建的版本。已有接入点保留。"
    "probe_failed" -> "平台探针未通过，请在诊断中查看结果码并检查安装包。"
    "host_start_failed", "core_start_failed", "startup_failed" -> "连接服务启动失败，请重试；若持续失败，请检查诊断和安装包。"
    "deadline_exceeded", "timeout" -> "等待连接超时，请检查网络后重试。"
    "canceled" -> "操作已取消，可以重新连接。"
    "core_stopped", "core_unavailable" -> "连接服务已停止，请重新准备连接。"
    "invalid_request" -> "信息未通过校验，请检查地址、端口或当前应用范围。"
    "data_plane_failed" -> "内网访问中断，保护接口已保留，请重新应用接管或重连。"
    "private_dns_unsupported" -> "当前私人 DNS 设置不兼容，请调整后重试。"
    "resources_too_large" -> "发布服务超出手机加载上限，当前只显示已读取的部分服务。"
    "capture_failed" -> "内网接管未能应用，请重新应用范围；仍失败可在诊断中查看原因。"
    "recovery_intent_corrupt" -> "连接恢复记录无法读取，请在诊断中确认后处理。"
    else -> gatewayAuthenticationCode(code)?.let { "网关拒绝登录（错误码 $it），请检查账号、密码或验证码后重新连接。" }
        ?: "操作未完成，请重试；详细原因可在诊断中查看。"
}

internal fun captureScopeLabel(mode: String, count: Int): String = when (mode) {
    "include" -> "仅选择的应用 · $count 个包"
    "exclude" -> "排除选择的应用 · $count 个包"
    else -> "全部应用"
}

internal fun captureStateLabel(state: String): String = when (state) {
    "running" -> "接管已启用"
    "needs_update" -> "正在同步接管"
    "failed_protected" -> "内网接管需要处理"
    "stopped" -> "接管已停止"
    else -> "接管尚未启用"
}

internal fun connectionPhase(state: CoreSnapshot, point: PointStatus?): String = when {
    !state.active -> "准备连接"
    !state.ready -> "正在准备连接"
    point == null -> "添加你的第一个接入点"
    state.authentication.any { it.pointID == point.id } -> "等待身份验证"
    point.hasError -> "连接需要处理"
    point.state in setOf("connecting", "authenticating") -> "正在登录"
    point.state == "reconnecting" -> "正在重新连接"
    point.state == "online" && state.tunState == "running" -> "内网接管已启用"
    point.state == "online" -> "网关已连接 · ${captureStateLabel(state.tunState)}"
    else -> "尚未连接"
}

internal fun recoveryLabel(state: String): String = when (state) {
    "running" -> "连接服务正常"
    "starting", "restoring", "stabilizing", "debouncing" -> "正在恢复连接"
    "waitingNetwork", "waiting_network", "waitingForNetwork" -> "等待可用网络"
    "waitingUnlock", "waiting_unlock", "waitingForUnlock" -> "等待解锁手机"
    "backoff" -> "等待重试"
    "failedProtected", "failed_protected", "paused" -> "恢复需要处理"
    "stopped" -> "已停止"
    else -> "正在确认连接状态"
}
