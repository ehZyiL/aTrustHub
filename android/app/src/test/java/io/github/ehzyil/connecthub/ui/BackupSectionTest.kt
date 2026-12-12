package io.github.ehzyil.connecthub.ui

import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithText
import io.github.ehzyil.connecthub.core.BackupPlan
import io.github.ehzyil.connecthub.core.BackupSnapshot
import io.github.ehzyil.connecthub.core.BackupSnapshotFile
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config

/** 设置页的备份分区：能配远端、能看状态、恢复前必须先看预览。 */
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [34], qualifiers = "w400dp-h2000dp")
class BackupSectionTest {
    @get:Rule
    val compose = createComposeRule()

    private fun render(backup: BackupSnapshot) {
        compose.setContent { HubTheme { BackupSection(backup, enabled = true) } }
    }

    @Test
    fun showsRemoteFormWhenUnconfigured() {
        compose.setContent { HubTheme { BackupSection(BackupSnapshot(), enabled = true) } }
        compose.onNodeWithText("备份与同步").assertIsDisplayed()
        compose.onNodeWithText("WebDAV 地址").assertIsDisplayed()
        compose.onNodeWithText("保存远端配置").assertIsDisplayed()
    }

    @Test
    fun showsStatusForConfiguredRemote() {
        render(BackupSnapshot(configured = true, endpoint = "https://file.example.com/dav/u/webdav",
            points = 3, rev = 7, conflicts = 1, snapshots = listOf(BackupSnapshotFile("20261212T193000.enc.json", 2048))))
        compose.onNodeWithText("https://file.example.com/dav/u/webdav").assertIsDisplayed()
        compose.onNodeWithText("3 个接入点 · 版本 7 · 1 份本地备份 · 1 条冲突").assertIsDisplayed()
        compose.onNodeWithText("恢复最近备份").assertIsDisplayed()
    }

    @Test
    fun showsFailureAndMessage() {
        render(BackupSnapshot(configured = true, endpoint = "https://x/dav", failure = "WebDAV 认证失败（401）",
            message = "已生成本地备份"))
        compose.onNodeWithText("WebDAV 认证失败（401）").assertIsDisplayed()
        compose.onNodeWithText("已生成本地备份").assertIsDisplayed()
    }

    @Test
    fun showsRestorePreviewWithCounts() {
        render(BackupSnapshot(configured = true, endpoint = "https://x/dav",
            plan = BackupPlan(source = "WebDAV · connect-hub.enc.json", deviceName = "笔记本",
                added = listOf("接入点 A"), removed = listOf("接入点 C"),
                settingsChanged = true, secretsChanged = 2)))
        compose.onNodeWithText("恢复预览 · WebDAV · connect-hub.enc.json").assertIsDisplayed()
        compose.onNodeWithText("来自 笔记本").assertIsDisplayed()
        compose.onNodeWithText("＋ 接入点 A").assertIsDisplayed()
        compose.onNodeWithText("－ 接入点 C").assertIsDisplayed()
        compose.onNodeWithText("确认恢复").assertIsDisplayed()
        compose.onNodeWithText("取消").assertIsDisplayed()
    }
}
