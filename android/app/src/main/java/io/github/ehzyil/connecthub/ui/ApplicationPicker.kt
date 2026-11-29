package io.github.ehzyil.connecthub.ui

import android.Manifest
import android.content.pm.PackageManager
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.selection.toggleable
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.HorizontalDivider
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.material3.Checkbox
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.produceState
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.Alignment
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext

private data class InstalledApplication(val packageName: String, val label: String, val uid: Int, val related: List<String>)

@Composable
internal fun ApplicationPicker(initial: Set<String>, save: (Set<String>) -> Unit, dismiss: () -> Unit) {
    val context = LocalContext.current
    var failure by remember { mutableStateOf(false) }
    val applications by produceState<List<InstalledApplication>?>(null) {
        value = runCatching { withContext(Dispatchers.IO) {
            val manager = context.packageManager
            @Suppress("DEPRECATION")
            manager.getInstalledApplications(0).filter { it.uid != context.applicationInfo.uid &&
                manager.checkPermission(Manifest.permission.INTERNET, it.packageName) == PackageManager.PERMISSION_GRANTED }
                .map { app -> InstalledApplication(app.packageName, app.loadLabel(manager).toString(), app.uid,
                    manager.getPackagesForUid(app.uid)?.toList() ?: listOf(app.packageName)) }
                .sortedWith(compareBy(String.CASE_INSENSITIVE_ORDER) { it.label })
        } }.getOrElse { failure = true; emptyList() }
    }
    var selection by rememberSaveable { mutableStateOf(initial.toList()) }
    val chosen = selection.toSet()
    var query by rememberSaveable { mutableStateOf("") }
    FormPage("选择手机应用", dismiss, footer = {
        HubButton(enabled = applications != null && !failure && chosen.size <= 256,
            onClick = { save(chosen); dismiss() }, modifier = Modifier.fillMaxWidth()) { Text("确认选择 · ${chosen.size} 个包") }
    }) {
            Text("共享 UID 的应用会一起选择。工作资料需单独配置。", style = MaterialTheme.typography.bodySmall, color = HubColors.Muted)
            OutlinedTextField(query, { query = it.take(256) }, label = { Text("搜索名称或包名") }, singleLine = true, modifier = Modifier.fillMaxWidth())
            if (applications == null) Text("正在读取应用")
            if (failure) Text("无法读取应用列表，请返回后重试。", color = MaterialTheme.colorScheme.error)
            LazyColumn(Modifier.fillMaxWidth().heightIn(max = 440.dp)) {
                items(applications.orEmpty().filter { it.label.contains(query, true) || it.packageName.contains(query, true) }, key = { it.packageName }) { app ->
                    val checked = app.packageName in chosen
                    val canChange = checked || (chosen + app.related).size <= 256
                    Row(Modifier.fillMaxWidth().toggleable(checked, enabled = canChange, role = Role.Checkbox, onValueChange = { selected ->
                            val related = app.related.toSet()
                            selection = (if (selected) chosen + related else chosen - related).toList()
                        }).padding(vertical = 12.dp), verticalAlignment = Alignment.CenterVertically) {
                        Checkbox(checked, null, enabled = canChange)
                        Column(Modifier.weight(1f)) {
                            Text(app.label)
                            Text(app.packageName, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                            if (app.related.size > 1) Text("共享 UID · ${app.related.size} 个包一起生效", style = MaterialTheme.typography.bodySmall)
                        }
                    }
                    HorizontalDivider()
                }
            }
            val installed = applications.orEmpty().flatMap { it.related + it.packageName }.toSet()
            val missing = chosen - installed
            if (applications != null && missing.isNotEmpty()) Text("${missing.size} 个已选包当前不可见/已卸载；应用接管将明确失败，不扩大范围。")
            if (applications != null && missing.isNotEmpty()) TextButton(onClick = { selection = (chosen - missing).toList() }) { Text("移除这些失效选择") }
    }
}
