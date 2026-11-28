package io.github.ehzyil.connecthub.ui

import androidx.compose.runtime.mutableStateOf
import androidx.compose.ui.semantics.SemanticsProperties
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.assertIsEnabled
import androidx.compose.ui.test.assertIsNotEnabled
import androidx.compose.ui.test.hasTestTag
import androidx.compose.ui.test.junit4.StateRestorationTester
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performScrollToNode
import androidx.compose.ui.test.performTextInput
import androidx.test.ext.junit.runners.AndroidJUnit4
import io.github.ehzyil.connecthub.core.CoreSnapshot
import io.github.ehzyil.connecthub.core.PointStatus
import io.github.ehzyil.connecthub.core.ProbeSnapshot
import org.json.JSONObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith

@RunWith(AndroidJUnit4::class)
class ConnectionFlowUiTest {
    @get:Rule val compose = createComposeRule()
    private val point = PointStatus("fixture", "测试连接", "easyconnect", "offline", 1, "", false)
    private fun configuration() = JSONObject().put("points", org.json.JSONArray().put(JSONObject()
        .put("id", point.id).put("name", point.name).put("server", "vpn.example").put("port", 443)
        .put("protocol", point.protocol).put("authMode", "psw").put("username", "fixture"))).toString()

    @Test fun openingAppAutomaticallyLoadsSavedPointsBeforeOfferingAdd() {
        val state = mutableStateOf(CoreSnapshot())
        var starts = 0
        compose.setContent { HubTheme { HubScreen(state.value, ProbeSnapshot(), start = { starts++ }, stop = {}, retry = {}, startProbe = {}, notifications = null) } }
        compose.runOnIdle {
            assertEquals(1, starts)
            state.value = CoreSnapshot(active = true, ready = true, config = "{\"points\":[]}")
        }
        compose.onNodeWithText("添加接入点").performClick()
        compose.onNodeWithTag("point-name").assertIsDisplayed()
        compose.onNodeWithText("保存并连接").assertIsDisplayed()
    }

    @Test fun entryInitializationSurvivesRecreationAndDoesNotRestartAfterStop() {
        val state = mutableStateOf(CoreSnapshot())
        var starts = 0
        val restoration = StateRestorationTester(compose)
        restoration.setContent { HubTheme { HubScreen(state.value, ProbeSnapshot(), { starts++ }, {}, {}, {}, null) } }
        compose.runOnIdle { assertEquals(1, starts); state.value = CoreSnapshot(active = true, ready = true) }
        restoration.emulateSavedInstanceStateRestore()
        compose.runOnIdle { state.value = CoreSnapshot() }
        compose.runOnIdle { assertEquals(1, starts) }
    }

    @Test fun existingSessionIsShownWithoutStartingAnotherCore() {
        var starts = 0
        compose.setContent { HubTheme { HubScreen(CoreSnapshot(active = true, ready = true, config = configuration(), points = listOf(point)),
            ProbeSnapshot(), { starts++ }, {}, {}, {}, null) } }
        compose.onNodeWithTag("point-fixture").assertIsDisplayed()
        compose.runOnIdle { assertEquals(0, starts) }
    }

    @Test fun missingPasswordContinuesFromConnectionCardIntoLogin() {
        compose.setContent { HubTheme { HubScreen(CoreSnapshot(active = true, ready = true, config = configuration(), points = listOf(point)),
            ProbeSnapshot(), {}, {}, {}, {}, null) } }
        compose.onNodeWithTag("point-fixture").assertIsDisplayed().performClick()
        compose.onNodeWithTag("connect-password").assertIsDisplayed()
        compose.onNodeWithTag("connect-submit").assertIsDisplayed()
    }

    @Test fun passwordIsClearedWhenPageStateIsRestored() {
        val restoration = StateRestorationTester(compose)
        restoration.setContent { HubTheme { ConnectPage(point, null, true, {}) } }
        compose.onNodeWithTag("connect-password").performTextInput("fixture-password")
        // Password semantics expose the masked value on a real device.
        assertTrue(compose.onNodeWithTag("connect-password").fetchSemanticsNode().config[SemanticsProperties.EditableText].text.isNotEmpty())
        restoration.emulateSavedInstanceStateRestore()
        assertEquals("", compose.onNodeWithTag("connect-password").fetchSemanticsNode().config[SemanticsProperties.EditableText].text)
    }

    @Test fun onlineGatewayWithoutTunDoesNotClaimCaptureIsEnabled() {
        val online = point.copy(state = "online")
        compose.setContent { HubTheme { ConnectionCard(CoreSnapshot(active = true, ready = true, tunState = "needs_update"), online, true,
            {}, {}, {}, {}, {}, {}, {}, false) } }
        compose.onNodeWithText("网关已登录，内网接管尚未就绪。").assertIsDisplayed()
        compose.onNodeWithText("网关已连接 · 正在同步接管").assertIsDisplayed()
    }

    @Test fun passwordLoginRequiresAnAvailableOrEnteredPassword() {
        compose.setContent { HubTheme { ConnectPage(point, null, true, {}) } }
        compose.onNodeWithTag("connect-submit").assertIsNotEnabled()
        compose.onNodeWithTag("connect-password").performTextInput("fixture-password")
        compose.onNodeWithTag("connect-submit").assertIsEnabled()
    }

    @Test fun offlineWebsiteContinuesToConnectionPage() {
        var dismissed = false
        var connecting = false
        compose.setContent { HubTheme { WebsiteLauncher("https://example.com/", CoreSnapshot(),
            dismiss = { dismissed = true }, opened = {}, goConnect = { connecting = true }) } }
        compose.onNodeWithText("去连接网关").performClick()
        compose.runOnIdle { assertTrue(dismissed); assertTrue(connecting) }
    }

    @Test fun tabsKeepTheirOwnPositionWhenSwitchingBetweenLongListsAndSettings() {
        val points = (0..19).map { point.copy(id = "fixture-$it", name = "测试连接 $it") }
        compose.setContent { HubTheme { HubScreen(CoreSnapshot(active = true, ready = true, points = points),
            ProbeSnapshot(), {}, {}, {}, {}, null) } }
        compose.onNodeWithTag("hub-list").performScrollToNode(hasTestTag("point-fixture-19"))
        compose.onNodeWithText("设置", useUnmergedTree = true).performClick()
        compose.onNodeWithText("允许恢复已选择的连接").assertIsDisplayed()
        compose.onNodeWithText("连接", useUnmergedTree = true).performClick()
        compose.onNodeWithTag("point-fixture-19").assertIsDisplayed()
    }

    @Test fun serviceSearchSurvivesSwitchingTabs() {
        compose.setContent { HubTheme { HubScreen(CoreSnapshot(), ProbeSnapshot(), {}, {}, {}, {}, null) } }
        compose.onNodeWithText("内网服务", useUnmergedTree = true).performClick()
        compose.onNodeWithTag("service-search").performTextInput("fixture-search")
        compose.onNodeWithText("设置", useUnmergedTree = true).performClick()
        compose.onNodeWithText("内网服务", useUnmergedTree = true).performClick()
        assertEquals("fixture-search", compose.onNodeWithTag("service-search").fetchSemanticsNode().config[SemanticsProperties.EditableText].text)
    }

    @Test fun loadingAndErrorRowsCanChangeWhileServiceAndSettingsPagesAreVisible() {
        val state = mutableStateOf(CoreSnapshot(active = true, ready = true))
        compose.setContent { HubTheme { HubScreen(state.value, ProbeSnapshot(), {}, {}, {}, {}, null) } }
        compose.onNodeWithText("内网服务", useUnmergedTree = true).performClick()
        compose.onNodeWithTag("service-search").performTextInput("fixture-search")
        compose.runOnIdle { state.value = state.value.copy(busy = true) }
        compose.onNodeWithTag("service-search").assertIsDisplayed()
        compose.runOnIdle { state.value = state.value.copy(busy = false, preparationFailure = "vpn_permission_required") }
        compose.onNodeWithTag("service-search").assertIsDisplayed()
        compose.runOnIdle { state.value = state.value.copy(preparationFailure = "") }
        compose.onNodeWithText("设置", useUnmergedTree = true).performClick()
        compose.runOnIdle { state.value = state.value.copy(busy = true) }
        compose.onNodeWithText("允许恢复已选择的连接").assertIsDisplayed()
        compose.runOnIdle { state.value = state.value.copy(busy = false) }
        compose.onNodeWithText("内网服务", useUnmergedTree = true).performClick()
        assertEquals("fixture-search", compose.onNodeWithTag("service-search").fetchSemanticsNode().config[SemanticsProperties.EditableText].text)
    }
}
