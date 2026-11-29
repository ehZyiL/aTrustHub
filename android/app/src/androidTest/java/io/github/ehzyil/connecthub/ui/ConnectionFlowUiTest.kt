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
import io.github.ehzyil.connecthub.core.CommandResult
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

    @Test fun missingPasswordOpensTheConnectionEditor() {
        compose.setContent { HubTheme { HubScreen(CoreSnapshot(active = true, ready = true, config = configuration(), points = listOf(point)),
            ProbeSnapshot(), {}, {}, {}, {}, null) } }
        compose.onNodeWithTag("point-fixture").assertIsDisplayed().performClick()
        compose.onNodeWithTag("point-password").assertIsDisplayed()
        compose.onNodeWithTag("save-point").assertIsDisplayed()
        compose.onNodeWithText("登录信息").assertIsDisplayed()
    }

    @Test fun passwordIsClearedWhenPageStateIsRestored() {
        val restoration = StateRestorationTester(compose)
        val source = JSONObject().put("id", point.id).put("name", point.name).put("server", "vpn.example")
            .put("port", 443).put("protocol", point.protocol).put("username", "fixture").put("authMode", "psw")
        restoration.setContent { HubTheme { PointEditor(source.toString(), true, {}) } }
        compose.onNodeWithTag("point-password").performTextInput("fixture-password")
        // Password semantics expose the masked value on a real device.
        assertTrue(compose.onNodeWithTag("point-password").fetchSemanticsNode().config[SemanticsProperties.EditableText].text.isNotEmpty())
        restoration.emulateSavedInstanceStateRestore()
        assertEquals("", compose.onNodeWithTag("point-password").fetchSemanticsNode().config[SemanticsProperties.EditableText].text)
    }

    @Test fun onlineGatewayWithoutTunDoesNotClaimCaptureIsEnabled() {
        val online = point.copy(state = "online")
        compose.setContent { HubTheme { ConnectionCard(CoreSnapshot(active = true, ready = true, tunState = "needs_update"), online, true,
            {}, {}, {}, {}, {}, {}, false) } }
        compose.onNodeWithText("网关已登录，内网接管尚未就绪。").assertIsDisplayed()
        compose.onNodeWithText("网关已连接 · 正在同步接管").assertIsDisplayed()
        compose.onNodeWithText("断开连接").assertIsDisplayed()
        compose.onNodeWithText("接管哪些手机应用").assertDoesNotExist()
        compose.onNodeWithText("退出登录并清除凭据").assertDoesNotExist()
        compose.onNodeWithText("登录信息").assertDoesNotExist()
    }

    @Test fun gatewayAuthenticationRejectionShowsItsCodeWithoutCertificateAdvice() {
        val rejected = point.copy(state = "error", hasError = true, failureCode = "gateway_auth_rejected_1")
        compose.setContent { HubTheme { ConnectionCard(CoreSnapshot(active = true, ready = true), rejected, true,
            {}, {}, {}, {}, {}, {}, false) } }
        compose.onNodeWithText("网关拒绝登录（错误码 1），请检查账号、密码或验证码后重新连接。").assertIsDisplayed()
        compose.onNodeWithText("读取网关证书").assertDoesNotExist()
    }

    @Test fun passwordLoginRequiresAnAvailableOrEnteredPassword() {
        val source = JSONObject().put("id", point.id).put("name", point.name).put("server", "vpn.example")
            .put("port", 443).put("protocol", point.protocol).put("username", "fixture").put("authMode", "psw")
        compose.setContent { HubTheme { PointEditor(source.toString(), true, {}, state = CoreSnapshot(), connectOnSave = true) } }
        compose.onNodeWithTag("save-point").assertIsNotEnabled()
        compose.onNodeWithTag("point-password").performTextInput("fixture-password")
        compose.onNodeWithTag("save-point").assertIsEnabled()
    }

    @Test fun captureSettingsLiveUnderMoreMenuWhileCardShowsOnlyConnectionActions() {
        var captureOpened = false
        var edits = 0
        val online = point.copy(state = "online")
        compose.setContent { HubTheme { ConnectionCard(CoreSnapshot(active = true, ready = true, tunState = "running",
            captureConfigured = true, appliedApplicationMode = "all"), online, true, {}, { edits++ }, {},
            {}, { captureOpened = true }, {}, false) } }
        compose.onNodeWithText("断开连接").assertIsDisplayed()
        compose.onNodeWithText("连接").assertDoesNotExist()
        compose.onNodeWithText("接管哪些手机应用").assertDoesNotExist()
        compose.onNodeWithText("登录信息").assertDoesNotExist()
        compose.onNodeWithTag("point-menu-fixture").performClick()
        compose.onNodeWithText("接管哪些手机应用").assertIsDisplayed().performClick()
        compose.runOnIdle { assertTrue(captureOpened) }
    }

    @Test fun editingCredentialsKeepsSecretsOutOfSavedConfigAndPreservesBlankFields() {
        val source = JSONObject().put("id", point.id).put("name", point.name).put("server", "vpn.example")
            .put("port", 443).put("protocol", point.protocol).put("username", "fixture").put("authMode", "psw")
        val state = CoreSnapshot(ready = true, points = listOf(point.copy(saveCredentials = true, saveSessions = true, passwordAvailable = true)))
        var submitted = ""
        var credentials: io.github.ehzyil.connecthub.core.CredentialUpdate? = null
        compose.setContent { HubTheme { PointEditor(source.toString(), true, {}, save = { config, _, update ->
            submitted = config; credentials = update; "save"
        }, state = state) } }
        compose.onNodeWithTag("save-point").performClick()
        compose.runOnIdle {
            assertTrue(!submitted.contains("password"))
            assertTrue(!submitted.contains("totp"))
            assertEquals("", credentials?.password)
            assertEquals("", credentials?.totp)
            assertEquals(true, credentials?.saveCredentials)
            assertEquals(true, credentials?.saveSessions)
        }
    }

    @Test fun newConnectionCollectsLoginCredentialsInTheEditor() {
        var submitted = ""
        var credentialUpdate: io.github.ehzyil.connecthub.core.CredentialUpdate? = null
        var connectAfterSave: Boolean? = null
        val state = mutableStateOf(CoreSnapshot())
        compose.setContent { HubTheme { PointEditor(null, true, {}, save = { config, _, update ->
            submitted = config; credentialUpdate = update; "save"
        }, state = state.value, saved = { _, connect -> connectAfterSave = connect }, connectOnSave = true) } }
        compose.onNodeWithTag("point-name").performTextInput("测试网关")
        compose.onNodeWithTag("point-server").performTextInput("vpn.example:443")
        compose.onNodeWithTag("point-username").performTextInput("fixture")
        compose.onNodeWithTag("save-point").assertIsNotEnabled()
        compose.onNodeWithTag("point-password").performTextInput("fixture-secret")
        compose.onNodeWithTag("save-point").performClick()
        compose.runOnIdle {
            assertTrue(!submitted.contains("fixture-secret"))
            assertEquals("fixture-secret", credentialUpdate?.password)
            state.value = state.value.copy(operations = listOf(CommandResult("save", "point.save", "", "accepted")))
        }
        compose.runOnIdle { assertEquals(true, connectAfterSave) }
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
