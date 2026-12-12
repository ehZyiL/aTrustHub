package io.github.ehzyil.connecthub.ui

import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import org.junit.Assert.assertEquals
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [34], qualifiers = "w360dp-h640dp")
class UpdateBannerTest {
    @get:Rule
    val compose = createComposeRule()

    @Test
    fun showsVersionSummaryAndRunsCallbacks() {
        var downloads = 0
        var dismissals = 0
        compose.setContent {
            HubTheme {
                UpdateBanner(
                    AvailableUpdate(
                        version = "0.4.0",
                        url = "https://example.com/api/public/desktop-updates/download",
                        notes = "## Connect Hub v0.4.0\n\n- 修复上传速度\n- 其它改动",
                        size = 1234L,
                    ),
                    onDownload = { downloads++ },
                    onDismiss = { dismissals++ },
                )
            }
        }
        compose.onNodeWithText("有新版本 v0.4.0").assertIsDisplayed()
        // 摘要取第一行正文：Markdown 标题行与列表前缀都不该出现在提示里。
        compose.onNodeWithText("修复上传速度").assertIsDisplayed()
        compose.onNodeWithTag("update-download").performClick()
        compose.onNodeWithTag("update-dismiss").performClick()
        assertEquals(1, downloads)
        assertEquals(1, dismissals)
    }

    @Test
    fun notesWithoutBodyFallBackToNoDescription() {
        compose.setContent {
            HubTheme {
                UpdateBanner(
                    AvailableUpdate("0.4.1", "https://example.com/app.apk", "## 只有标题", 1L),
                    onDownload = {},
                    onDismiss = {},
                )
            }
        }
        compose.onNodeWithText("有新版本 v0.4.1").assertIsDisplayed()
        compose.onNodeWithText("## 只有标题").assertDoesNotExist()
    }
}
