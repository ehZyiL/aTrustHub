package io.github.ehzyil.connecthub.ui

import androidx.compose.runtime.mutableStateOf
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performTextReplacement
import io.github.ehzyil.connecthub.core.CommandResult
import io.github.ehzyil.connecthub.core.CoreSnapshot
import io.github.ehzyil.connecthub.core.PointStatus
import io.github.ehzyil.connecthub.core.ProbeSnapshot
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
class HubScreenTest {
    @get:Rule val compose = createComposeRule()

    @Test fun savingCorrectedCredentialsConnectsDespitePreviousAuthenticationError() {
        val point = PointStatus("point", "Fixture", "easyconnect", "error", 1, "", true,
            passwordAvailable = true, failureCode = "action_required")
        val state = mutableStateOf(CoreSnapshot(active = true, ready = true, captureConfigured = true,
            points = listOf(point), config = """{"points":[{"id":"point","name":"Fixture","protocol":"easyconnect","server":"vpn.example","port":443,"username":"fixture","authMode":"psw"}]}"""))
        val connected = mutableListOf<String>()
        var password = ""
        compose.setContent { HubTheme { HubScreen(state.value, ProbeSnapshot(), {}, {}, {}, {}, null,
            savePoint = { _, _, update -> password = update.password; "save" }, connectPoint = { value, _ -> connected += value.id }) } }
        compose.onNodeWithTag("point-point").performClick()
        compose.onNodeWithTag("point-password").performTextReplacement("corrected-password")
        compose.onNodeWithTag("save-point").performClick()
        compose.runOnIdle { state.value = state.value.copy(operations = listOf(CommandResult("save", "point.save", "point", "accepted"))) }
        compose.runOnIdle {
            assertEquals("corrected-password", password)
            assertEquals(listOf("point"), connected)
        }
        compose.onNodeWithTag("save-point").assertDoesNotExist()
    }
}
