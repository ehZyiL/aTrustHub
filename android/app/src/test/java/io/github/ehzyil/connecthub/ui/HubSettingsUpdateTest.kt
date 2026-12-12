package io.github.ehzyil.connecthub.ui

import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import io.github.ehzyil.connecthub.core.CoreSnapshot
import io.github.ehzyil.connecthub.core.ProbeSnapshot
import org.junit.Assert.assertEquals
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config

/**
 * 设置页里的更新入口：启动时的静默检查之外，用户需要一个能主动点的地方。
 */
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [34], qualifiers = "w360dp-h2000dp")
class HubSettingsUpdateTest {
    @get:Rule
    val compose = createComposeRule()

    private fun settings(
        updateUi: UpdateUiState = UpdateUiState(),
        onCheck: () -> Unit = {},
        onDownload: (AvailableUpdate) -> Unit = {},
    ) {
        compose.setContent {
            HubTheme {
                HubSettingsPage(
                    state = CoreSnapshot(),
                    probe = ProbeSnapshot(),
                    enabled = false,
                    start = {}, stop = {}, retry = {}, startProbe = {}, notifications = null,
                    currentVersion = "0.3.4",
                    updateUi = updateUi,
                    onCheckUpdate = onCheck,
                    onDownloadUpdate = onDownload,
                )
            }
        }
    }

    @Test
    fun showsCurrentVersionAndCheckEntry() {
        var checks = 0
        settings(onCheck = { checks++ })
        compose.onNodeWithText("当前版本 v0.3.4").assertIsDisplayed()
        compose.onNodeWithText("检查更新").assertIsDisplayed().performClick()
        assertEquals(1, checks)
    }

    @Test
    fun showsResultMessageAfterCheck() {
        settings(updateUi = UpdateUiState(message = "当前已是最新版本 v0.3.4"))
        compose.onNodeWithText("当前已是最新版本 v0.3.4").assertIsDisplayed()
    }

    @Test
    fun offersDownloadWhenNewerVersionFound() {
        val update = AvailableUpdate("0.4.0", "https://example.com/app.apk", "## 更新", 1L)
        var downloaded: AvailableUpdate? = null
        settings(updateUi = UpdateUiState(available = update, message = "发现新版本 v0.4.0"),
            onDownload = { downloaded = it })
        compose.onNodeWithText("发现新版本 v0.4.0").assertIsDisplayed()
        compose.onNodeWithText("去下载 v0.4.0").assertIsDisplayed().performClick()
        assertEquals("0.4.0", downloaded?.version)
    }

    @Test
    fun hidesCheckButtonWhileChecking() {
        settings(updateUi = UpdateUiState(checking = true))
        compose.onNodeWithText("正在检查…").assertIsDisplayed()
    }
}
