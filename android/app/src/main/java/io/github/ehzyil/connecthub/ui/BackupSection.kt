package io.github.ehzyil.connecthub.ui

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.unit.dp
import io.github.ehzyil.connecthub.core.BackupSnapshot
import io.github.ehzyil.connecthub.core.CoreStatus

/**
 * 设置页里的备份入口。
 *
 * 和「诊断记录」一样：设置页只放一行状态与入口，真正的操作在独立页面里，
 * 那里有整屏高度和独立滚动，恢复预览也不会把设置页撑长。
 */
@Composable
internal fun BackupPanel(backup: BackupSnapshot, enabled: Boolean) {
    var open by rememberSaveable { mutableStateOf(false) }
    SectionCard("备份与同步", "整包加密后传到自己的 WebDAV；口令不上传，忘了就解不开。") {
        Text(backupStatusLine(backup), style = MaterialTheme.typography.bodySmall, color = HubColors.Muted)
        if (backup.busy && backup.message.isNotEmpty()) {
            Text(backup.message, style = MaterialTheme.typography.bodySmall)
        }
        if (backup.failure.isNotEmpty()) {
            Text(backup.failure, style = MaterialTheme.typography.bodySmall,
                color = MaterialTheme.colorScheme.error)
        }
        TextButton(onClick = { open = true }, modifier = Modifier.testTag("backup-open")) {
            Text(if (backup.configured) "打开备份与同步" else "配置备份与同步")
        }
    }
    if (open) BackupPage(backup, enabled) { open = false }
}

/**
 * 备份与同步的独立页面。手机上没有「记住口令」：密码与口令每次操作现输，
 * core 不持久化它们（见 OpenShareSecrets 的密钥策略）。
 */
@Composable
internal fun BackupPage(backup: BackupSnapshot, enabled: Boolean, dismiss: () -> Unit) {
    var editing by rememberSaveable { mutableStateOf(!backup.configured) }
    var testing by rememberSaveable { mutableStateOf(false) }
    var endpoint by rememberSaveable(backup.endpoint) { mutableStateOf(backup.endpoint) }
    var user by rememberSaveable(backup.user) { mutableStateOf(backup.user) }
    var remoteDir by rememberSaveable(backup.remoteDir) { mutableStateOf(backup.remoteDir) }
    var password by rememberSaveable { mutableStateOf("") }
    var passphrase by rememberSaveable { mutableStateOf("") }

    // 连接测试通过后 state_poll 会带回新地址；那一刻才收起表单。
    LaunchedEffect(backup.endpoint, backup.failure, backup.configured) {
        if (testing) {
            testing = false
            if (backup.configured && backup.endpoint == endpoint.trim()) {
                editing = false
            }
        }
    }

    val ready = enabled && passphrase.isNotBlank() && !backup.busy
    val canSync = ready && backup.configured

    FormPage("备份与同步", dismiss, footer = {
        Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
            backup.plan?.let {
                Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    HubButton(enabled = passphrase.isNotBlank() && !backup.busy,
                        onClick = { CoreStatus.backupApply(passphrase) },
                        modifier = Modifier.weight(1f).testTag("backup-apply")) { Text("确认恢复") }
                    TextButton(onClick = { CoreStatus.backupCancel() }) { Text("取消") }
                }
            }
            Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                HubButton(enabled = passphrase.isNotBlank() && !backup.busy,
                    onClick = { CoreStatus.backupLocal(passphrase) },
                    modifier = Modifier.weight(1f).testTag("backup-local")) { Text("本地备份") }
                HubButton(enabled = canSync, onClick = { CoreStatus.backupSync(passphrase, password) },
                    modifier = Modifier.weight(1f).testTag("backup-sync")) { Text(if (backup.busy) "处理中…" else "同步") }
            }
            HubButton(enabled = canSync, onClick = { CoreStatus.backupPreview(passphrase, password) },
                modifier = Modifier.fillMaxWidth().testTag("backup-restore")) { Text("从云端恢复") }
            Text(backupStatusLine(backup), style = MaterialTheme.typography.bodySmall, color = HubColors.Muted)
        }
    }) {
        // 结果放正文最上面：页脚是固定的，长文案会被屏幕裁掉。
        if (backup.failure.isNotEmpty()) {
            Text(backup.failure, style = MaterialTheme.typography.bodyMedium,
                color = MaterialTheme.colorScheme.error, modifier = Modifier.testTag("backup-failure"))
        }
        if (backup.message.isNotEmpty()) {
            Text(backup.message, style = MaterialTheme.typography.bodyMedium,
                modifier = Modifier.testTag("backup-message"))
        }
        Text("整包加密后传到自己的 WebDAV；口令只参与派生密钥，不会上传，也不会存在手机里。",
            style = MaterialTheme.typography.bodyMedium, color = HubColors.Muted)

        Text("远端", style = MaterialTheme.typography.titleSmall)
        if (editing) {
            OutlinedTextField(endpoint, { endpoint = it.take(512) }, modifier = Modifier.fillMaxWidth().testTag("backup-endpoint"),
                label = { Text("WebDAV 地址") }, singleLine = true, enabled = enabled)
            OutlinedTextField(user, { user = it.take(128) }, modifier = Modifier.fillMaxWidth().testTag("backup-user"),
                label = { Text("用户名") }, singleLine = true, enabled = enabled)
            OutlinedTextField(remoteDir, { remoteDir = it.take(256) }, modifier = Modifier.fillMaxWidth().testTag("backup-dir"),
                label = { Text("远端目录（默认 /connect-hub）") }, singleLine = true, enabled = enabled)
            OutlinedTextField(password, { password = it.take(256) }, modifier = Modifier.fillMaxWidth().testTag("backup-password-config"),
                label = { Text("WebDAV 密码（用于连接测试）") }, singleLine = true, enabled = enabled,
                visualTransformation = PasswordVisualTransformation())
            HubButton(enabled = enabled && endpoint.isNotBlank() && !testing, onClick = {
                testing = true
                CoreStatus.backupConfigure(endpoint, user, password, remoteDir)
            }, modifier = Modifier.fillMaxWidth().testTag("backup-save")) {
                Text(if (testing) "正在测试连接…" else "测试连接并保存")
            }
            Text("先连上、写得进、读得回，才保存这份远端配置。",
                style = MaterialTheme.typography.bodySmall, color = HubColors.Muted)
        } else {
            Text(backup.endpoint, style = MaterialTheme.typography.bodySmall)
            if (backup.user.isNotEmpty()) {
                Text("账号 ${backup.user}", style = MaterialTheme.typography.bodySmall, color = HubColors.Muted)
            }
            TextButton(onClick = { editing = true }) { Text("修改远端配置") }
        }

        Text("口令与密码", style = MaterialTheme.typography.titleSmall)
        OutlinedTextField(password, { password = it.take(256) }, modifier = Modifier.fillMaxWidth().testTag("backup-password"),
            label = { Text("WebDAV 密码（不保存，每次同步都要带）") }, singleLine = true, enabled = enabled,
            visualTransformation = PasswordVisualTransformation())
        OutlinedTextField(passphrase, { passphrase = it.take(256) }, modifier = Modifier.fillMaxWidth().testTag("backup-passphrase"),
            label = { Text("备份口令") }, singleLine = true, enabled = enabled,
            visualTransformation = PasswordVisualTransformation())

        val plan = backup.plan
        if (plan != null) {
            Text("恢复预览", style = MaterialTheme.typography.titleSmall)
            Text(plan.source, style = MaterialTheme.typography.bodySmall, color = HubColors.Muted)
            if (plan.deviceName.isNotEmpty()) {
                Text("来自 ${plan.deviceName}", style = MaterialTheme.typography.bodySmall, color = HubColors.Muted)
            }
            Text("新增 ${plan.added.size} · 删除 ${plan.removed.size} · 修改 ${plan.changed.size}" +
                if (plan.settingsChanged) " · 设置会变" else "",
                style = MaterialTheme.typography.bodySmall, color = HubColors.Muted)
            plan.added.take(8).forEach { Text("＋ $it", style = MaterialTheme.typography.bodySmall) }
            plan.removed.take(8).forEach {
                Text("－ $it", style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.error)
            }
            plan.changed.take(8).forEach { Text("～ $it", style = MaterialTheme.typography.bodySmall) }
            Text("确认前不会改动本机配置；恢复时会先自动留一份保护性备份。",
                style = MaterialTheme.typography.bodySmall, color = HubColors.Muted)
        }

        Text("本地备份", style = MaterialTheme.typography.titleSmall)
        if (backup.snapshots.isEmpty()) {
            Text("还没有本地备份。", style = MaterialTheme.typography.bodySmall, color = HubColors.Muted)
        }
        backup.snapshots.take(5).forEach { item ->
            Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                Text(snapshotLabel(item.name), style = MaterialTheme.typography.bodySmall,
                    modifier = Modifier.weight(1f))
                TextButton(enabled = enabled && passphrase.isNotBlank() && !backup.busy,
                    onClick = { CoreStatus.backupPreview(passphrase, password, item.name) }) { Text("恢复") }
            }
        }
        Text("保留最近 10 份，另外每天留一份最多 30 天。",
            style = MaterialTheme.typography.bodySmall, color = HubColors.Muted)
    }
}

/** 文件名是 20261212T193000.enc.json，摊平成好读的时间。 */
internal fun snapshotLabel(name: String): String {
    val digits = name.filter { it.isDigit() }
    if (digits.length < 13) return name
    return "${digits.substring(0, 4)}-${digits.substring(4, 6)}-${digits.substring(6, 8)} " +
        "${digits.substring(8, 10)}:${digits.substring(10, 12)}"
}

private fun backupStatusLine(backup: BackupSnapshot): String {
    val parts = mutableListOf<String>()
    if (backup.points > 0) parts += "${backup.points} 个接入点"
    if (backup.rev > 0) parts += "版本 ${backup.rev}"
    if (backup.snapshots.isNotEmpty()) parts += "${backup.snapshots.size} 份本地备份"
    if (backup.conflicts > 0) parts += "${backup.conflicts} 条冲突"
    if (!backup.configured) parts += "还没有配置远端"
    return if (parts.isEmpty()) "还没有备份记录" else parts.joinToString(" · ")
}
