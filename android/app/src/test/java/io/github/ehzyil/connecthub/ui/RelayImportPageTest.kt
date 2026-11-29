package io.github.ehzyil.connecthub.ui

import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.ui.Modifier
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.assertIsNotEnabled
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performScrollTo
import io.github.ehzyil.connecthub.core.CoreSnapshot
import io.github.ehzyil.connecthub.core.RelayImportPreview
import org.junit.Assert.assertEquals
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [34], qualifiers = "w360dp-h640dp")
@GraphicsMode(GraphicsMode.Mode.NATIVE)
class RelayImportPageTest {
    @get:Rule val compose = createComposeRule()

    private val fingerprint = "6775e567e314ec1b1d77e5a1105b5c118624d9661c5f92ef3afdbe21b43c24c4"

    private fun preview(existing: Boolean = false, existingVersion: Int = 0) = RelayImportPreview(
        "192.168.1.24", 8642, "UvQt9Exo17lFKpXsxeDLnQ", fingerprint, "同事的分享", 1, existing, existingVersion)

    private fun show(state: CoreSnapshot) {
        compose.setContent { HubTheme { Column(Modifier.verticalScroll(rememberScrollState())) {
            RelayImportPage(state, true) {}
        } } }
    }

    @Test fun aFreshCodeShowsWhatWillBeImported() {
        show(CoreSnapshot(relaySupported = true, relayPreview = preview()))
        compose.onNodeWithText("同事的分享").performScrollTo().assertIsDisplayed()
        compose.onNodeWithText("192.168.1.24:8642").performScrollTo().assertIsDisplayed()
        compose.onNodeWithText("分享口令（v1，分享级授权）").performScrollTo().assertIsDisplayed()
        compose.onNodeWithTag("relay-import-submit").assertIsNotEnabled()
    }

    @Test fun anAlreadyAddedShareWarnsBeforeUpdating() {
        show(CoreSnapshot(relaySupported = true, relayPreview = preview(existing = true, existingVersion = 1)))
        compose.onNodeWithTag("relay-import-existing").performScrollTo().assertIsDisplayed()
        compose.onNodeWithText("仍然更新导入").assertIsDisplayed()
    }

    @Test fun aPairedNodeCannotBeDowngradedByThePasteFlow() {
        show(CoreSnapshot(relaySupported = true, relayPreview = preview(existing = true, existingVersion = 2)))
        compose.onNodeWithTag("relay-import-paired").performScrollTo().assertIsDisplayed()
        compose.onNodeWithTag("relay-import-submit").assertIsNotEnabled()
    }

    @Test fun invalidCodeMessagesStayStableForTheUi() {
        assertEquals("不是有效的分享口令：请确认复制完整，且对方仍在使用该分享。", relayImportFailure("invalid_code"))
        assertEquals("这个分享已经通过邀请码配对添加（按设备授权，更安全），不能用口令覆盖。需要改用口令导入时，请先删除该接入点。",
            relayImportFailure("already_paired"))
        assertEquals("当前应用核心不支持导入分享，请安装完整构建版本。", relayImportFailure("unsupported"))
        assertEquals(failureMessage("operation_failed"), relayImportFailure("operation_failed"))
    }
}
