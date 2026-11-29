package io.github.ehzyil.connecthub.ui

import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.ui.Modifier
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performScrollTo
import androidx.compose.ui.test.performTextReplacement
import io.github.ehzyil.connecthub.core.CoreSnapshot
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [34], qualifiers = "w360dp-h640dp")
@GraphicsMode(GraphicsMode.Mode.NATIVE)
class ServicesPageTest {
    @get:Rule val compose = createComposeRule()

    @Test fun temporaryAddressIsOptionalAndPreservesItsProtocolAndPort() {
        var opened = ""
        compose.setContent { HubTheme { Column(Modifier.verticalScroll(rememberScrollState())) {
            ServicesPage(CoreSnapshot(), emptyList(), true, { _, _ -> }, { opened = it }, {}, {}, {})
        } } }
        compose.onNodeWithTag("temporary-address").assertDoesNotExist()
        compose.onNodeWithText("打开其他网站").performScrollTo().performClick()
        compose.onNodeWithTag("temporary-address").performScrollTo().performTextReplacement("http://intranet.example:8080/")
        compose.onNodeWithText("选择浏览器并打开").performScrollTo().performClick()
        assertEquals("http://intranet.example:8080/", opened)
    }

    @Test fun websiteMenuChangesFavoriteWithoutOpeningTheWebsite() {
        val site = SavedSite("fixture", "测试工作台", "https://intranet.example/", "")
        var opens = 0
        var saved = emptyList<SavedSite>()
        compose.setContent { HubTheme { Column(Modifier.verticalScroll(rememberScrollState())) {
            ServicesPage(CoreSnapshot(), listOf(site), true, { next, complete -> saved = next; complete(true) },
                {}, { opens++ }, {}, {})
        } } }
        compose.onNodeWithText("取消收藏").assertDoesNotExist()
        compose.onNodeWithTag("site-menu-fixture").performScrollTo().performClick()
        compose.onNodeWithText("编辑网站").assertIsDisplayed()
        compose.onNodeWithText("取消收藏").performClick()
        assertEquals(0, opens)
        assertEquals(site.id, saved.single().id)
        assertFalse(saved.single().favorite)
    }
}
