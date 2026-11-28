package io.github.ehzyil.connecthub.ui

import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.assertIsNotEnabled
import androidx.compose.runtime.mutableStateOf
import androidx.compose.ui.test.junit4.StateRestorationTester
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performScrollTo
import androidx.compose.ui.test.performTextReplacement
import org.json.JSONObject
import io.github.ehzyil.connecthub.core.CommandResult
import io.github.ehzyil.connecthub.core.CoreSnapshot
import io.github.ehzyil.connecthub.core.CredentialUpdate
import io.github.ehzyil.connecthub.core.PointStatus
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
class PointEditorTest {
    @get:Rule val compose = createComposeRule()
    private val source = JSONObject().put("id", "point").put("name", "测试接入点").put("server", "vpn.example")
        .put("protocol", "easyconnect").put("port", 443).put("username", "fixture")
        .put("certificateSHA256", "ab".repeat(32)).put("remoteDNS", "10.0.0.53")
        .put("createdAt", 1234).put("disabledApps", org.json.JSONArray().put("app"))

    @Test fun fullScreenEditorKeepsSaveVisibleAndPreservesUneditedAdvancedFields() {
        var saved = JSONObject()
        var address = ""
        var closed = false
        val state = mutableStateOf(CoreSnapshot())
        var credentials: CredentialUpdate? = null
        compose.setContent { HubTheme { PointEditor(source.toString(), true, { closed = true }, { text, input, update ->
            saved = JSONObject(text); address = input; credentials = update; "save"
        }, state.value) } }
        compose.onNodeWithTag("point-name").assertIsDisplayed().performTextReplacement("新名称")
        compose.onNodeWithTag("save-point").assertIsDisplayed().performClick()
        compose.runOnIdle {
            assertEquals("新名称", saved.getString("name"))
            assertEquals("fixture", saved.getString("username"))
            assertEquals(source.getString("certificateSHA256"), saved.getString("certificateSHA256"))
            assertEquals("10.0.0.53", saved.getString("remoteDNS"))
            assertEquals(1234, saved.getInt("createdAt"))
            assertEquals("app", saved.getJSONArray("disabledApps").getString(0))
            assertEquals("vpn.example:443", address)
            assertEquals("", credentials?.password)
            assertEquals(false, closed)
            state.value = state.value.copy(operations = listOf(CommandResult("save", "point.save", "point", "accepted")))
        }
        compose.runOnIdle { assertEquals(true, closed) }
    }

    @Test fun advancedFieldsAreReachableOnSmallScreenAndInvalidDnsPreventsSave() {
        compose.setContent { HubTheme { PointEditor(source.toString(), true, {}) } }
        compose.onNodeWithText("展开高级设置 · DNS / 证书 / 路由").performScrollTo().performClick()
        compose.onNodeWithTag("VPN DNS（选填）").performScrollTo().performTextReplacement("999.0.0.1")
        compose.onNodeWithText("请输入有效的 IPv4 地址").assertIsDisplayed()
        compose.onNodeWithTag("save-point").assertIsDisplayed().assertIsNotEnabled()
    }

    @Test fun failedSaveKeepsDraftAndAllowsRetry() {
        val state = mutableStateOf(CoreSnapshot())
        var closed = false
        compose.setContent { HubTheme { PointEditor(source.toString(), true, { closed = true }, { _, _, _ -> "save" }, state.value) } }
        compose.onNodeWithTag("point-name").performTextReplacement("尚未保存")
        compose.onNodeWithTag("save-point").performClick()
        compose.runOnIdle { state.value = state.value.copy(operations = listOf(CommandResult("save", "point.save", "point", "failed", "not_persisted"))) }
        compose.onNodeWithText(failureMessage("not_persisted")).assertIsDisplayed()
        compose.onNodeWithText("尚未保存").assertIsDisplayed()
        compose.runOnIdle { assertEquals(false, closed) }
    }

    @Test fun certificateRepairAutomaticallyReadsAndShowsCertificateSection() {
        val requests = mutableListOf<Triple<String, String, String>>()
        compose.setContent { HubTheme { PointEditor(source.toString(), true, {}, state = CoreSnapshot(),
            readCertificateOnOpen = true, inspectGateway = { address, protocol, kind ->
                requests += Triple(address, protocol, kind)
                "inspection"
            }) } }
        compose.onNodeWithText("服务器证书").performScrollTo().assertIsDisplayed()
        compose.runOnIdle {
            assertEquals(listOf(Triple("vpn.example:443", "easyconnect", "certificate")), requests)
        }
    }

    @Test fun failedEasyConnectShowsCertificateProbeActionWithoutAssumingCause() {
        var repairRequested = false
        val point = PointStatus("point", "测试网关", "easyconnect", "error", 1, "", true,
            failureCode = "action_required")
        compose.setContent { HubTheme { ConnectionCard(CoreSnapshot(active = true, ready = true), point, true,
            connect = {}, edit = {}, repairCertificate = { repairRequested = true }, delete = {}, capture = {}, pin = {}, pinned = false) } }

        compose.onNodeWithText("若连接失败与证书有关，可读取证书并核对指纹。").assertIsDisplayed()
        compose.onNodeWithText("读取网关证书").assertIsDisplayed().performClick()
        compose.runOnIdle { assertEquals(true, repairRequested) }
    }

    @Test fun recreationRestoresNonSecretEditorDraft() {
        val restoration = StateRestorationTester(compose)
        restoration.setContent { HubTheme { PointEditor(source.toString(), true, {}) } }
        compose.onNodeWithTag("point-name").performTextReplacement("旋转后保留")
        restoration.emulateSavedInstanceStateRestore()
        compose.onNodeWithText("旋转后保留").assertIsDisplayed()
    }
}
