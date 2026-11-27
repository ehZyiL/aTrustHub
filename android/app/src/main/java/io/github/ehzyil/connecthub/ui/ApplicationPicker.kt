package io.github.ehzyil.connecthub.ui

import android.Manifest
import android.content.pm.PackageManager
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Checkbox
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.produceState
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext

private data class InstalledApplication(val packageName: String, val label: String, val uid: Int, val related: List<String>)

@Composable
internal fun ApplicationPicker(initial: Set<String>, save: (Set<String>) -> Unit, dismiss: () -> Unit) {
    val context = LocalContext.current
    val applications by produceState<List<InstalledApplication>?>(null) {
        value = withContext(Dispatchers.IO) {
            val manager = context.packageManager
            @Suppress("DEPRECATION")
            manager.getInstalledApplications(0).filter { it.packageName != context.packageName &&
                manager.checkPermission(Manifest.permission.INTERNET, it.packageName) == PackageManager.PERMISSION_GRANTED }
                .map { app -> InstalledApplication(app.packageName, app.loadLabel(manager).toString(), app.uid,
                    manager.getPackagesForUid(app.uid)?.toList() ?: listOf(app.packageName)) }
                .sortedWith(compareBy(String.CASE_INSENSITIVE_ORDER) { it.label })
        }
    }
    var chosen by remember { mutableStateOf(initial) }
    var query by remember { mutableStateOf("") }
    AlertDialog(onDismissRequest = dismiss, title = { Text("选择当前资料中的应用") }, text = {
        Column {
            Text("VPN 按 UID 生效；共享 UID 的包会一起选择。其他工作资料需在对应资料中配置。自身 UID 始终绕过。")
            OutlinedTextField(query, { query = it.take(256) }, label = { Text("搜索名称或包名") })
            if (applications == null) Text("正在读取应用")
            LazyColumn(Modifier.heightIn(max = 360.dp)) {
                items(applications.orEmpty().filter { it.label.contains(query, true) || it.packageName.contains(query, true) }, key = { it.packageName }) { app ->
                    Row {
                        Checkbox(app.packageName in chosen, { selected ->
                            val related = app.related.toSet()
                            chosen = if (selected) chosen + related else chosen - related
                        }, enabled = app.uid != context.applicationInfo.uid && (app.packageName in chosen || chosen.size + app.related.size <= 256))
                        Column {
                            Text(app.label)
                            Text(app.packageName)
                            if (app.related.size > 1) Text("共享 UID ${app.uid} · ${app.related.size} 个包")
                        }
                    }
                }
            }
            val installed = applications.orEmpty().map { it.packageName }.toSet()
            val missing = chosen - installed
            if (applications != null && missing.isNotEmpty()) Text("${missing.size} 个已选包当前不可见/已卸载；应用接管将明确失败，不扩大范围。")
            if (applications != null && missing.isNotEmpty()) TextButton(onClick = { chosen = chosen - missing }) { Text("移除这些失效选择") }
        }
    }, confirmButton = { TextButton(enabled = applications != null && chosen.size <= 256, onClick = { save(chosen); dismiss() }) { Text("选择 ${chosen.size} 个包") } },
        dismissButton = { TextButton(onClick = dismiss) { Text("取消") } })
}
