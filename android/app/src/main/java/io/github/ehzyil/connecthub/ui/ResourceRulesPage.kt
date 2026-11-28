package io.github.ehzyil.connecthub.ui

import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.material3.Button
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Modifier
import io.github.ehzyil.connecthub.core.CoreSnapshot
import io.github.ehzyil.connecthub.core.CoreStatus

@Composable
internal fun ResourceRulesPage(state: CoreSnapshot, id: String, enabled: Boolean, dismiss: () -> Unit) {
    val page = state.resources?.takeIf { it.pointID == id }
    val operation = state.operations.lastOrNull { it.operation == "resources.page" && it.pointID == id }
    FormPage("网络规则与诊断", dismiss, footer = {
        OutlinedButton(onClick = { CoreStatus.resources(id) }, enabled = enabled, modifier = Modifier.fillMaxWidth()) { Text("刷新网络规则") }
    }) {
        Text("以下为授权资源快照，系统接管和网站可用性需分别确认。")
        if (operation?.state == "failed") Text(failureMessage(operation.code), color = MaterialTheme.colorScheme.error)
        if (page == null) Text(if (state.busy) "正在读取…" else "暂无规则，请刷新")
        else {
            Text("共 ${page.total} 项")
            page.rows.forEach { row -> Text(row.label); HorizontalDivider() }
            if (page.next >= 0) Button(onClick = { CoreStatus.resources(id, page.next) }, enabled = enabled) { Text("下一页") }
        }
    }
}
