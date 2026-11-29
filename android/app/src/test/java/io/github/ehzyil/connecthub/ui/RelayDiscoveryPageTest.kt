package io.github.ehzyil.connecthub.ui

import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.ui.Modifier
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performScrollTo
import io.github.ehzyil.connecthub.core.CoreSnapshot
import io.github.ehzyil.connecthub.core.RelayCandidateRow
import io.github.ehzyil.connecthub.core.RelayDiscoveryState
import io.github.ehzyil.connecthub.core.RelayPairState
import io.github.ehzyil.connecthub.core.RelayState
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [34], qualifiers = "w360dp-h640dp")
@GraphicsMode(GraphicsMode.Mode.NATIVE)
class RelayDiscoveryPageTest {
    @get:Rule val compose = createComposeRule()

    private val shareID = "UvQt9Exo17lFKpXsxeDLnQ"

    private fun show(relay: RelayState) {
        compose.setContent { HubTheme { Column(Modifier.verticalScroll(rememberScrollState())) {
            RelayDiscoveryPage(CoreSnapshot(relaySupported = true, relay = relay), true, {}) {}
        } } }
    }

    @Test fun aPairingCandidateOffersAnInvitationJoin() {
        show(RelayState(true, RelayDiscoveryState(true, listOf(
            RelayCandidateRow("同事的分享", "CH-x", "192.168.1.24", 8642, "wlan0", true, shareID, 1)))))
        compose.onNodeWithText("同事的分享").performScrollTo().assertIsDisplayed()
        compose.onNodeWithText("192.168.1.24:8642 · wlan0", substring = true).assertIsDisplayed()
        compose.onNodeWithTag("relay-join-$shareID").assertIsDisplayed()
    }

    @Test fun aV1OnlyCandidateIsListedWithoutPairing() {
        show(RelayState(true, RelayDiscoveryState(true, listOf(
            RelayCandidateRow("旧版分享", "CH-y", "192.168.1.30", 8643, "wlan0", false, shareID, 1)))))
        compose.onNodeWithText("仅口令").performScrollTo().assertIsDisplayed()
        compose.onNodeWithText("对方未开启配对；请让对方显示分享口令后导入", substring = true).assertIsDisplayed()
        compose.onNodeWithTag("relay-join-$shareID").assertDoesNotExist()
    }

    @Test fun theVerificationCodeIsShownWhileWaiting() {
        show(RelayState(true, RelayDiscoveryState(true, emptyList()),
            RelayPairState("pending", "4821", "device-1", System.currentTimeMillis() + 240_000, "192.168.1.24", "")))
        compose.onNodeWithTag("relay-pair-verification").performScrollTo().assertIsDisplayed()
        compose.onNodeWithText("等待 192.168.1.24 的设备批准…", substring = true).assertIsDisplayed()
    }

    @Test fun anApprovedPairingCanBeCompleted() {
        show(RelayState(true, RelayDiscoveryState(true, emptyList()),
            RelayPairState("approved", "", "device-1", 0, "192.168.1.24", "")))
        compose.onNodeWithTag("relay-pair-finish").performScrollTo().assertIsDisplayed()
    }

    @Test fun anEmptySearchExplainsWhatToDo() {
        show(RelayState(true, RelayDiscoveryState(false, emptyList()), RelayPairState()))
        compose.onNodeWithText("没有发现分享。可以让对方开启发现，或直接粘贴分享口令导入。").performScrollTo().assertIsDisplayed()
    }
}
