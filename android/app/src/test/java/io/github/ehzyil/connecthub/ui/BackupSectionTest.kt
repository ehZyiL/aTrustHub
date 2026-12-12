package io.github.ehzyil.connecthub.ui

import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import io.github.ehzyil.connecthub.core.BackupPlan
import io.github.ehzyil.connecthub.core.BackupSnapshot
import io.github.ehzyil.connecthub.core.BackupSnapshotFile
import org.junit.Assert.assertEquals
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config

/** 备份入口与独立页面：和诊断一样，设置页只留一行，操作在页面里。 */
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [34], qualifiers = "w400dp-h2000dp")
class BackupSectionTest {
    @get:Rule
    val compose = createComposeRule()

    @Test
    fun settingsCardShowsStatusAndEntry() {
        compose.setContent {
            HubTheme {
                BackupPanel(BackupSnapshot(configured = true, endpoint = "https://file.example.com/dav/u/webdav",
                    points = 3, rev = 7, conflicts = 1,
                    snapshots = listOf(BackupSnapshotFile("20261212T193000.enc.json", 2048))), enabled = true)
            }
        }
        compose.onNodeWithText("备份与同步").assertIsDisplayed()
        compose.onNodeWithText("3 个接入点 · 版本 7 · 1 份本地备份 · 1 条冲突").assertIsDisplayed()
        compose.onNodeWithText("打开备份与同步").assertIsDisplayed()
    }

    @Test
    fun unconfiguredSaysSo() {
        compose.setContent { HubTheme { BackupPanel(BackupSnapshot(), enabled = true) } }
        compose.onNodeWithText("还没有配置远端").assertIsDisplayed()
        compose.onNodeWithText("配置备份与同步").assertIsDisplayed()
    }

    @Test
    fun entryOpensPageWithRemoteForm() {
        compose.setContent { HubTheme { BackupPanel(BackupSnapshot(), enabled = true) } }
        compose.onNodeWithTag("backup-open").performClick()
        compose.onNodeWithText("WebDAV 地址").assertIsDisplayed()
        compose.onNodeWithTag("backup-save").assertIsDisplayed()
        compose.onNodeWithText("测试连接并保存").assertIsDisplayed()
        compose.onNodeWithTag("backup-password-config").assertIsDisplayed()
        compose.onNodeWithTag("backup-passphrase").assertIsDisplayed()
        compose.onNodeWithTag("backup-sync").assertIsDisplayed()
    }

    @Test
    fun configuredPageShowsRemoteWithoutForm() {
        compose.setContent {
            HubTheme {
                BackupPage(BackupSnapshot(configured = true, endpoint = "https://file.example.com/dav/u/webdav",
                    user = "u1"), enabled = true) {}
            }
        }
        compose.onNodeWithText("https://file.example.com/dav/u/webdav").assertIsDisplayed()
        compose.onNodeWithText("账号 u1").assertIsDisplayed()
        compose.onNodeWithText("修改远端配置").assertIsDisplayed()
    }

    @Test
    fun pageShowsFailureAndRestorePreview() {
        compose.setContent {
            HubTheme {
                BackupPage(BackupSnapshot(configured = true, endpoint = "https://x/dav",
                    failure = "WebDAV 认证失败（401）", message = "已生成本地备份",
                    plan = BackupPlan(source = "WebDAV · connect-hub.enc.json", deviceName = "笔记本",
                        added = listOf("接入点 A"), removed = listOf("接入点 C"),
                        settingsChanged = true, secretsChanged = 2)), enabled = true) {}
            }
        }
        compose.onNodeWithTag("backup-failure").assertIsDisplayed()
        compose.onNodeWithText("WebDAV 认证失败（401）").assertIsDisplayed()
        compose.onNodeWithText("已生成本地备份").assertIsDisplayed()
        compose.onNodeWithText("恢复预览").assertIsDisplayed()
        compose.onNodeWithText("来自 笔记本").assertIsDisplayed()
        compose.onNodeWithText("＋ 接入点 A").assertIsDisplayed()
        compose.onNodeWithText("－ 接入点 C").assertIsDisplayed()
        compose.onNodeWithTag("backup-apply").assertIsDisplayed()
    }

    @Test
    fun snapshotLabelIsReadable() {
        assertEquals("2026-12-12 19:30", snapshotLabel("20261212T193000.enc.json"))
        assertEquals("odd name", snapshotLabel("odd name"))
    }
}
