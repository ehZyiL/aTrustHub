package io.github.ehzyil.connecthub.ui

import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.ui.Modifier
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.assertIsEnabled
import androidx.compose.ui.test.assertIsNotEnabled
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performScrollTo
import io.github.ehzyil.connecthub.core.CoreSnapshot
import io.github.ehzyil.connecthub.core.PointStatus
import io.github.ehzyil.connecthub.core.ShareDiscoveryState
import io.github.ehzyil.connecthub.core.ShareLANAddress
import io.github.ehzyil.connecthub.core.ShareInvitation
import io.github.ehzyil.connecthub.core.SharePairSnapshot
import io.github.ehzyil.connecthub.core.SharePairRequestStatus
import io.github.ehzyil.connecthub.core.ShareSnapshot
import io.github.ehzyil.connecthub.core.ShareView
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [34], qualifiers = "w360dp-h640dp")
@GraphicsMode(GraphicsMode.Mode.NATIVE)
class SharePageTest {
    @get:Rule val compose = createComposeRule()

    private val point = PointStatus("p1", "公司 VPN", "easyconnect", "online", 1, "", false)

    private fun share(view: ShareView = ShareView(), addresses: List<ShareLANAddress> = emptyList(),
                      discovery: ShareDiscoveryState = ShareDiscoveryState(), startupPaused: Boolean = false,
                      lanInvalidated: Boolean = false) = ShareSnapshot(view, lanInvalidated, 1, addresses, discovery, startupPaused)

    private fun show(state: CoreSnapshot, pointID: String? = null) {
        compose.setContent { HubTheme { Column(Modifier.verticalScroll(rememberScrollState())) {
            SharePage(state, pointID, true) {}
        } } }
    }

    @Test fun anOldCoreHidesTheShareEntry() {
        show(CoreSnapshot(shareSupported = false))
        compose.onNodeWithText("当前安装的应用核心不支持局域网分享。请安装完整的构建版本。").assertIsDisplayed()
        compose.onNodeWithTag("share-enable").assertDoesNotExist()
    }

    @Test fun enablingNeedsAnAddressAndAPoint() {
        show(CoreSnapshot(points = listOf(point), shareSupported = true))
        compose.onNodeWithTag("share-enable").assertIsNotEnabled()
    }

    @Test fun anAddressFromTheCoreEnablesTheForm() {
        val state = CoreSnapshot(points = listOf(point), shareSupported = true,
            share = share(addresses = listOf(ShareLANAddress("wlan0", "192.168.1.24", "192.168.1.0/24"))))
        show(state, "p1")
        compose.onNodeWithTag("share-address-192.168.1.24").performScrollTo().performClick()
        compose.onNodeWithTag("share-enable").assertIsEnabled()
        compose.onNodeWithText("wlan0 · 192.168.1.24 · 192.168.1.0/24").assertIsDisplayed()
    }

    @Test fun aPausedShareOffersResumeAndExplainsThePolicy() {
        val state = CoreSnapshot(points = listOf(point), shareSupported = true, share = share(
            view = ShareView(enabled = true, paused = true, state = "waiting", pointID = "p1", pointName = "公司 VPN"),
            addresses = listOf(ShareLANAddress("wlan0", "192.168.1.24")), startupPaused = true))
        show(state)
        compose.onNodeWithText("分享已暂停").assertIsDisplayed()
        compose.onNodeWithTag("share-resume").assertIsDisplayed()
        compose.onNodeWithText("应用核心已重启，分享按策略保持暂停；确认局域网后手动恢复。").assertIsDisplayed()
    }

    @Test fun aLANChangeExplainsThatTheOldInstanceStopped() {
        val state = CoreSnapshot(shareSupported = true, share = share(
            view = ShareView(enabled = true, paused = true, state = "waiting"), lanInvalidated = true))
        show(state)
        compose.onNodeWithText("局域网已变化，旧实例已停止。确认地址或网络后恢复；地址变化需要关闭后重新开启。").assertIsDisplayed()
    }

    @Test fun aRunningShareShowsTheBoundEndpointAndKeepsTheCodeBehindAClick() {
        val state = CoreSnapshot(shareSupported = true, share = share(
            view = ShareView(enabled = true, state = "running", pointID = "p1", address = "192.168.1.24", port = 8642,
                clients = 2, certExpiry = 1730000000000L)))
        show(state)
        compose.onNodeWithText("192.168.1.24:8642").assertIsDisplayed()
        compose.onNodeWithText("活跃客户端：2").assertIsDisplayed()
        compose.onNodeWithTag("share-code-text").assertDoesNotExist()
        compose.onNodeWithTag("share-code").assertIsDisplayed()
        compose.onNodeWithTag("share-copy-code").assertDoesNotExist()
    }

    @Test fun aFetchedCodeIsSelectableWithItsWarning() {
        val state = CoreSnapshot(shareSupported = true, shareCode = "CH1-192.168.1.24-8642-fingerprint-token", share = share(
            view = ShareView(enabled = true, state = "running", address = "192.168.1.24", port = 8642)))
        show(state)
        compose.onNodeWithTag("share-code-text").assertIsDisplayed()
        compose.onNodeWithTag("share-copy-code").assertIsDisplayed()
        compose.onNodeWithText("分享口令等同授权：任何拿到它的人都能访问该接入点，且不能按设备撤销。请通过可信渠道发送；不要发到群聊或截图分享。")
            .assertIsDisplayed()
    }

    @Test fun closingTheShareAsksForConfirmationFirst() {
        val state = CoreSnapshot(shareSupported = true, share = share(
            view = ShareView(enabled = true, state = "running", address = "192.168.1.24", port = 8642)))
        show(state)
        compose.onNodeWithTag("share-close").performScrollTo().performClick()
        compose.onNodeWithText("关闭并删除分享身份？").assertIsDisplayed()
        compose.onNodeWithText("取消").performClick()
        compose.onNodeWithText("关闭并删除分享身份？").assertDoesNotExist()
    }

    @Test fun aDisabledShareHidesTheCloseAction() {
        show(CoreSnapshot(points = listOf(point), shareSupported = true, share = share()))
        compose.onNodeWithTag("share-close").assertDoesNotExist()
    }

    @Test fun theDiscoveryStateIsVisibleAndRetryableAfterAFailedSave() {
        val state = CoreSnapshot(shareSupported = true, share = share(
            view = ShareView(enabled = true, state = "running", discoveryEnabled = true),
            discovery = ShareDiscoveryState("idle", "", "", suppressed = true)))
        show(state)
        compose.onNodeWithText("当前已停止发布，但偏好保存失败。").performScrollTo().assertIsDisplayed()
        compose.onNodeWithText("重试保存偏好").performScrollTo().assertIsDisplayed()
    }

    @Test fun anUnbroadcastShareExplainsTheReason() {
        val state = CoreSnapshot(shareSupported = true, share = share(
            view = ShareView(enabled = true, state = "running", discoveryEnabled = true, interfaceName = "wlan0"),
            discovery = ShareDiscoveryState("idle", reason = "绑定的网卡不在当前局域网候选中（当前：wlan1 / 192.168.31.238）")))
        show(state)
        compose.onNodeWithText("网卡：wlan0").assertIsDisplayed()
        compose.onNodeWithTag("share-discovery-reason").performScrollTo().assertIsDisplayed()
        compose.onNodeWithText("未广播原因：绑定的网卡不在当前局域网候选中（当前：wlan1 / 192.168.31.238）", substring = true)
            .assertIsDisplayed()
    }

    @Test fun theDiscoveryNameCanBeEditedInPlace() {
        val state = CoreSnapshot(shareSupported = true, share = share(
            view = ShareView(enabled = true, state = "running", discoveryEnabled = true, discoveryName = "lab-share")))
        show(state)
        compose.onNodeWithText("修改公开名称").performScrollTo().performClick()
        compose.onNodeWithTag("share-discovery-rename").assertIsDisplayed()
    }

    @Test fun aReopenedInvitationStaysVisibleWithoutItsCode() {
        val state = CoreSnapshot(shareSupported = true, share = share(
            view = ShareView(enabled = true, state = "running", pairing = true, discoveryEnabled = true)),
            sharePair = SharePairSnapshot(invitation = ShareInvitation("inv-1", System.currentTimeMillis() + 240_000, 5, 0, false)))
        show(state)
        compose.onNodeWithText("邀请有效（邀请码只在创建时显示一次）").performScrollTo().assertIsDisplayed()
        compose.onNodeWithText("刷新或重新打开页面后不会再次显示 8 位邀请码。需要新码时，取消邀请后重新邀请即可。")
            .performScrollTo().assertIsDisplayed()
        compose.onNodeWithTag("share-pin").assertDoesNotExist()
        compose.onNodeWithText("取消邀请").performScrollTo().assertIsDisplayed()
    }

    @Test fun aPendingPairRequestIsShownForApproval() {
        val state = CoreSnapshot(shareSupported = true, share = share(
            view = ShareView(enabled = true, state = "running", pairing = true, discoveryEnabled = true)),
            sharePair = SharePairSnapshot(requests = listOf(SharePairRequestStatus(
                "req-1", "device-1", "同事的笔记本", "192.168.1.50", "4821", "pending", System.currentTimeMillis() + 60_000))))
        show(state)
        compose.onNodeWithText("同事的笔记本").performScrollTo().assertIsDisplayed()
        compose.onNodeWithText("核对码：4821", substring = true).performScrollTo().assertIsDisplayed()
        compose.onNodeWithText("批准").performScrollTo().assertIsDisplayed()
    }

    @Test fun aRelayPointIsNeverOfferedForSharing() {
        val relay = PointStatus("p2", "中继", "lan_relay", "online", 1, "", false)
        show(CoreSnapshot(points = listOf(point, relay), shareSupported = true,
            share = share(addresses = listOf(ShareLANAddress("wlan0", "192.168.1.24")))))
        compose.onNodeWithTag("share-point-p1").assertExists()
        compose.onNodeWithTag("share-point-p2").assertDoesNotExist()
    }
}
