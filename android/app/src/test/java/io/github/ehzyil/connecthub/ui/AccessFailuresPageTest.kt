package io.github.ehzyil.connecthub.ui

import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performScrollTo
import io.github.ehzyil.connecthub.core.*
import org.json.JSONObject
import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [34], qualifiers = "w360dp-h640dp")
@GraphicsMode(GraphicsMode.Mode.NATIVE)
class AccessFailuresPageTest {
    @get:Rule val compose = createComposeRule()
    private fun records(): AccessSnapshot = javaClass.classLoader!!.getResourceAsStream("business-events-v1.json")!!.use {
        mergeAccessPage(AccessSnapshot(), parseAccessPage(parseJSON(it.readBytes()) as JSONObject))
    }

    @Test fun recoveredNotRedAndCurrentPointStateDeterminesActions() {
        val events = records()
        val current = PointStatus("point-a", "当前接入点", "easyconnect", "online", 99, "new-version", false)
        var selected = ""
        compose.setContent { HubTheme {
            AccessFailuresPage(CoreSnapshot(ready = true, access = events, points = listOf(current)), {}, { selected = it }, {}, {})
        } }
        compose.onNodeWithTag("access-event-fixture-run:2").assertDoesNotExist()
        compose.onNodeWithTag("access-event-fixture-run:1").performScrollTo().performClick()
        compose.onNodeWithText("重新连接").assertDoesNotExist()
        compose.onNodeWithText("检查服务").assertDoesNotExist()
        compose.onNodeWithText("当前接入点：当前接入点 · online").performScrollTo().assertIsDisplayed()
        compose.onNodeWithText("查看接入点").performScrollTo().performClick()
        assertEquals("point-a", selected)
    }

    @Test fun nearbyGroupingNeverCombinesDifferentGenerationsOrOutcomes() {
        val failure = records().events.first()
        val repeated = failure.copy(sequence = 3, eventID = "fixture-run:3", finishedAt = failure.finishedAt + 1000)
        assertEquals(2, accessGroups(listOf(failure, repeated)).single().records.size)
        val changed = repeated.copy(attempts = repeated.attempts.map { it.copy(generation = 100) })
        assertEquals(2, accessGroups(listOf(failure, changed)).size)
        assertEquals(2, accessGroups(records().events).size)
    }
}
