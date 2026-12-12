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
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.unit.dp
import io.github.ehzyil.connecthub.core.BackupSnapshot
import io.github.ehzyil.connecthub.core.CoreStatus

/**
 * 设置页的「备份与同步」。手机上没有「记住口令」，每次操作都要现输：
 * 口令只参与派生密钥，不进状态、不落盘。
 */
@Composable
internal fun BackupSection(backup: BackupSnapshot, enabled: Boolean) {
    var editing by rememberSaveable { mutableStateOf(backup.endpoint.isEmpty()) }
    var endpoint by rememberSaveable(backup.endpoint) { mutableStateOf(backup.endpoint) }
    var user by rememberSaveable(backup.user) { mutableStateOf(backup.user) }
    var password by rememberSaveable { mutableStateOf("") }
    var remoteDir by rememberSaveable(backup.remoteDir) { mutableStateOf(backup.remoteDir) }
    var passphrase by rememberSaveable { mutableStateOf("") }

    SectionCard("备份与同步", "整包加密后传到自己的 WebDAV；口令不上传，忘了就解不开。") {
        if (editing) {
            OutlinedTextField(endpoint, { endpoint = it.take(512) }, modifier = Modifier.fillMaxWidth(),
                label = { Text("WebDAV 地址") }, singleLine = true, enabled = enabled)
            OutlinedTextField(user, { user = it.take(128) }, modifier = Modifier.fillMaxWidth(),
                label = { Text("用户名") }, singleLine = true, enabled = enabled)
            OutlinedTextField(password, { password = it.take(256) }, modifier = Modifier.fillMaxWidth(),
                label = { Text("密码（存进系统密钥，不进配置）") }, singleLine = true, enabled = enabled,
                visualTransformation = PasswordVisualTransformation())
            OutlinedTextField(remoteDir, { remoteDir = it.take(256) }, modifier = Modifier.fillMaxWidth(),
                label = { Text("远端目录（默认 /connect-hub）") }, singleLine = true, enabled = enabled)
            Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                HubButton(enabled = enabled && endpoint.isNotBlank(), onClick = {
                    // 密码不进 core：保存配置只写地址与账号，密码留在本页面上按次下传。
                    CoreStatus.backupConfigure(endpoint, user, remoteDir)
                    editing = false
                }, modifier = Modifier.weight(1f)) { Text("保存远端配置") }
                TextButton(onClick = { editing = false }) { Text("取消") }
            }
        } else {
            Text(backup.endpoint, style = MaterialTheme.typography.bodySmall, color = HubColors.Muted)
            TextButton(onClick = { editing = true }) { Text("修改远端配置") }
        }

        OutlinedTextField(password, { password = it.take(256) }, modifier = Modifier.fillMaxWidth(),
            label = { Text("WebDAV 密码（每次同步都要带，不保存）") }, singleLine = true, enabled = enabled,
            visualTransformation = PasswordVisualTransformation())
        OutlinedTextField(passphrase, { passphrase = it.take(256) }, modifier = Modifier.fillMaxWidth(),
            label = { Text("备份口令") }, singleLine = true, enabled = enabled,
            visualTransformation = PasswordVisualTransformation())
        val ready = enabled && passphrase.isNotBlank() && backup.configured && !backup.busy
        Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            HubButton(enabled = enabled && passphrase.isNotBlank() && !backup.busy,
                onClick = { CoreStatus.backupLocal(passphrase) }, modifier = Modifier.weight(1f)) { Text("本地备份") }
            HubButton(enabled = ready, onClick = { CoreStatus.backupSync(passphrase, password) },
                modifier = Modifier.weight(1f)) { Text(if (backup.busy) "处理中…" else "同步") }
        }
        Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            HubButton(enabled = ready, onClick = { CoreStatus.backupPreview(passphrase, password) },
                modifier = Modifier.weight(1f)) { Text("从云端恢复") }
            if (backup.snapshots.isNotEmpty()) {
                val latest = backup.snapshots.first()
                TextButton(enabled = enabled && passphrase.isNotBlank() && !backup.busy,
                    onClick = { CoreStatus.backupPreview(passphrase, password, latest.name) }) { Text("恢复最近备份") }
            }
        }
        Text(backupStatusLine(backup), style = MaterialTheme.typography.bodySmall, color = HubColors.Muted)
        if (backup.message.isNotEmpty()) Text(backup.message, style = MaterialTheme.typography.bodySmall)
        if (backup.failure.isNotEmpty()) Text(backup.failure, style = MaterialTheme.typography.bodySmall,
            color = MaterialTheme.colorScheme.error)
        val plan = backup.plan
        if (plan != null) {
            Column(Modifier.semantics { contentDescription = "备份恢复预览" },
                verticalArrangement = Arrangement.spacedBy(2.dp)) {
                Text("恢复预览 · ${plan.source}", style = MaterialTheme.typography.bodySmall)
                if (plan.deviceName.isNotEmpty()) {
                    Text("来自 ${plan.deviceName}", style = MaterialTheme.typography.bodySmall, color = HubColors.Muted)
                }
                Text("新增 ${plan.added.size} · 删除 ${plan.removed.size} · 修改 ${plan.changed.size}" +
                    if (plan.settingsChanged) " · 设置会变" else "",
                    style = MaterialTheme.typography.bodySmall, color = HubColors.Muted)
                plan.added.take(5).forEach { Text("＋ $it", style = MaterialTheme.typography.bodySmall) }
                plan.removed.take(5).forEach {
                    Text("－ $it", style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.error)
                }
                plan.changed.take(5).forEach { Text("～ $it", style = MaterialTheme.typography.bodySmall) }
                Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    HubButton(enabled = passphrase.isNotBlank() && !backup.busy,
                        onClick = { CoreStatus.backupApply(passphrase) }) { Text("确认恢复") }
                    TextButton(onClick = { CoreStatus.backupCancel() }) { Text("取消") }
                }
            }
        }
    }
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
