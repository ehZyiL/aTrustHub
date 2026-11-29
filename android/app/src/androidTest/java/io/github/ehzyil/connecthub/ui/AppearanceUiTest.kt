package io.github.ehzyil.connecthub.ui

import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.runtime.mutableStateOf
import androidx.compose.material3.MaterialTheme
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.luminance
import androidx.compose.ui.semantics.SemanticsActions
import androidx.compose.ui.test.assertIsSelected
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithContentDescription
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performScrollTo
import androidx.compose.ui.test.performSemanticsAction
import androidx.compose.ui.text.TextLayoutResult
import androidx.test.ext.junit.runners.AndroidJUnit4
import io.github.ehzyil.connecthub.core.CoreSnapshot
import io.github.ehzyil.connecthub.core.PointStatus
import io.github.ehzyil.connecthub.core.ProbeSnapshot
import io.github.ehzyil.connecthub.core.ResourcePage
import io.github.ehzyil.connecthub.core.ResourceRow
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith

@RunWith(AndroidJUnit4::class)
class AppearanceUiTest {
    @get:Rule val compose = createComposeRule()

    @Test fun settingsSwitchBothThemesImmediately() {
        val dark = mutableStateOf(true)
        compose.setContent { HubTheme(dark.value) {
            Column(Modifier.verticalScroll(rememberScrollState())) {
                HubSettingsPage(CoreSnapshot(), ProbeSnapshot(), false, {}, {}, {}, {}, null,
                    dark.value, { dark.value = it; true })
            }
        } }
        compose.onNodeWithText("浅色").performScrollTo().performClick().assertIsSelected()
        compose.runOnIdle { assertTrue(!dark.value) }
        compose.onNodeWithText("深色").performClick().assertIsSelected()
        compose.runOnIdle { assertTrue(dark.value) }
    }

    @Test fun darkWebsiteAddAndEditTextIsReadable() = websiteForms(true)
    @Test fun lightWebsiteAddAndEditTextIsReadable() = websiteForms(false)

    private fun websiteForms(dark: Boolean) {
        var background = Color.Unspecified
        val site = SavedSite("fixture", "测试工作台", "https://intranet.example/", "")
        compose.setContent { HubTheme(dark) {
            background = MaterialTheme.colorScheme.background
            Column(Modifier.verticalScroll(rememberScrollState())) {
                ServicesPage(CoreSnapshot(), listOf(site), true, { _, _ -> }, {}, {}, {}, {})
            }
        } }
        compose.onNodeWithText("添加网站收藏").performScrollTo().performClick()
        assertReadable("归属标签（选填）", background)
        compose.onNodeWithContentDescription("返回").performClick()
        compose.onNodeWithTag("site-menu-fixture").performScrollTo().performClick()
        compose.onNodeWithText("编辑网站").performClick()
        assertReadable("归属标签（选填）", background)
    }

    @Test fun darkServiceDetailsTextIsReadable() = serviceDetails(true)
    @Test fun lightServiceDetailsTextIsReadable() = serviceDetails(false)

    private fun serviceDetails(dark: Boolean) {
        var background = Color.Unspecified
        val point = PointStatus("fixture", "测试网关", "easyconnect", "online", 1, "1", false)
        val row = ResourceRow("测试服务", "service", type = "Web", description = "服务说明文字", url = "https://intranet.example/")
        val state = CoreSnapshot(active = true, ready = true, points = listOf(point),
            servicePages = mapOf(point.id to ResourcePage(point.id, 1, "1", listOf(row), -1, 1)))
        compose.setContent { HubTheme(dark) {
            background = MaterialTheme.colorScheme.background
            Column(Modifier.verticalScroll(rememberScrollState())) {
                ServicesPage(state, emptyList(), true, { _, _ -> }, {}, {}, {}, {})
            }
        } }
        compose.onNodeWithText("测试服务").performScrollTo().performClick()
        assertReadable("服务说明文字", background)
    }

    private fun assertReadable(text: String, background: Color) {
        val layouts = mutableListOf<TextLayoutResult>()
        compose.onNodeWithText(text).performScrollTo().performSemanticsAction(SemanticsActions.GetTextLayoutResult) { it(layouts) }
        val foreground = layouts.single().layoutInput.style.color
        val ratio = (maxOf(foreground.luminance(), background.luminance()) + .05f) /
            (minOf(foreground.luminance(), background.luminance()) + .05f)
        assertTrue("$text contrast $ratio", ratio >= 4.5f)
    }
}
