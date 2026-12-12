package io.github.ehzyil.connecthub.ui

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Row
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.unit.dp

/**
 * 「有新版本」提示条。只做提示与跳转：点「去下载」交给浏览器，安装由用户自己完成。
 * 版本说明只放第一行正文，完整日志在 cf-auth 的历史版本页上。
 */
@Composable
internal fun UpdateBanner(
    update: AvailableUpdate,
    onDownload: () -> Unit,
    onDismiss: () -> Unit,
) {
    val summary = update.notes.lineSequence()
        .map { it.trim().removePrefix("- ").trim() }
        .firstOrNull { it.isNotEmpty() && !it.startsWith("#") }
        .orEmpty()
        .replace("**", "")
        .take(80)

    SectionCard("有新版本 v${update.version}", summary) {
        Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            HubButton(onClick = onDownload, modifier = Modifier.weight(1f).testTag("update-download")) {
                Text("去下载")
            }
            TextButton(onClick = onDismiss, modifier = Modifier.testTag("update-dismiss")) { Text("稍后") }
        }
    }
}
