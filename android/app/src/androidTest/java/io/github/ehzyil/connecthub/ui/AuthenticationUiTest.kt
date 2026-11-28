package io.github.ehzyil.connecthub.ui

import androidx.compose.material3.MaterialTheme
import android.graphics.Bitmap
import android.graphics.Canvas
import android.graphics.Color
import android.graphics.Paint
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.Composable
import androidx.compose.ui.test.assertIsEnabled
import androidx.compose.ui.test.assertIsNotEnabled
import androidx.compose.ui.test.assertTextContains
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performTextInput
import io.github.ehzyil.connecthub.core.AuthenticationDetails
import io.github.ehzyil.connecthub.core.AuthenticationStatus
import io.github.ehzyil.connecthub.core.CoreSnapshot
import org.junit.Rule
import org.junit.Test
import org.junit.Assert.assertEquals
import java.io.ByteArrayOutputStream
import org.junit.runner.RunWith
import androidx.test.ext.junit.runners.AndroidJUnit4

@RunWith(AndroidJUnit4::class)
class AuthenticationUiTest {
    @get:Rule val compose = createComposeRule()


    private fun render(content: @Composable () -> Unit) {
        compose.setContent(content)
        compose.waitForIdle()
    }

    @Test fun pendingCaptchaShowsLoadingWithoutFindingManualAction() {
        val pending = AuthenticationStatus("captcha", "point", "attempt", 1, "captcha", System.currentTimeMillis() + 180000)
        render {
            MaterialTheme { AuthenticationPrompt(CoreSnapshot(ready = true, authentication = listOf(pending))) }
        }
        compose.onNodeWithText("正在加载验证码…").assertIsDisplayed()
    }

    private fun pending(id: String = "captcha") = AuthenticationStatus(id, "point", "attempt", 1, "captcha", System.currentTimeMillis() + 180000)
    private fun image(): ByteArray = ByteArrayOutputStream().use { output ->
        val bitmap = Bitmap.createBitmap(160, 48, Bitmap.Config.ARGB_8888)
        Canvas(bitmap).apply {
            drawColor(Color.WHITE)
            drawText("TEST", 8f, 36f, Paint().apply { color = Color.BLACK; textSize = 32f })
        }
        bitmap.compress(Bitmap.CompressFormat.PNG, 100, output)
        bitmap.recycle()
        output.toByteArray()
    }

    @Test fun pendingAutomaticallyLoadsAndDisplaysImageThenSubmitsVisibleAnswer() {
        val pending = pending()
        val bytes = image()
        val state = mutableStateOf(CoreSnapshot(ready = true, authentication = listOf(pending)))
        var requests = 0
        var submitted = ""
        render { HubTheme { AuthenticationPrompt(state.value, load = {
            requests++
            state.value = state.value.copy(details = AuthenticationDetails(it, "", "", bytes))
        }, answer = { scope, value, canceled ->
            assertEquals(pending, scope)
            assertEquals(false, canceled)
            submitted = value
        }) } }
        compose.onNodeWithTag("captcha-image").assertIsDisplayed()
        compose.onNodeWithTag("authentication-answer").performTextInput("fixture")
        compose.onNodeWithTag("authentication-answer").assertTextContains("fixture")
        compose.onNodeWithText("提交验证").performClick()
        compose.runOnIdle { assertEquals(1, requests); assertEquals("fixture", submitted) }
    }

    @Test fun undecodableImageIsExplicitAndCanBeRetriedWithoutSubmittingBlindly() {
        val pending = pending()
        val state = CoreSnapshot(ready = true, authentication = listOf(pending), details = AuthenticationDetails(pending, "", "", byteArrayOf(1, 2)))
        var requests = 0
        render { HubTheme { AuthenticationPrompt(state, load = { requests++ }) } }
        compose.onNodeWithText("验证码图片无法显示，请重试加载；仍失败可取消后重新连接。").assertIsDisplayed()
        compose.onNodeWithTag("captcha-image").assertDoesNotExist()
        compose.onNodeWithText("提交验证").assertIsNotEnabled()
        compose.onNodeWithText("重试加载").performClick()
        compose.runOnIdle { assertEquals(1, requests) }
    }

    @Test fun loadingFailureIsVisibleAndRetryReadsTheSameChallenge() {
        val pending = pending()
        val state = CoreSnapshot(ready = true, authentication = listOf(pending), authenticationFailureID = pending.id, authenticationFailure = "object_checksum")
        var requests = 0
        render { HubTheme { AuthenticationPrompt(state, load = { assertEquals(pending, it); requests++ }) } }
        compose.onNodeWithText(failureMessage("object_checksum")).assertIsDisplayed()
        compose.onNodeWithText("重试加载").assertIsEnabled().performClick()
        compose.runOnIdle { assertEquals(2, requests) }
    }

    @Test fun deferredChallengeRemainsDiscoverableAndExpiredCannotSubmit() {
        val pending = pending().copy(expiresAt = System.currentTimeMillis() - 1000)
        val state = CoreSnapshot(ready = true, authentication = listOf(pending), details = AuthenticationDetails(pending, "", "", image()))
        render { HubTheme { AuthenticationPrompt(state, load = {}, dismiss = {}) } }
        compose.onNodeWithText("验证码已过期，请取消后重新连接").assertIsDisplayed()
        compose.onNodeWithText("提交验证").assertIsNotEnabled()
        compose.onNodeWithText("稍后处理").performClick()
        compose.onNodeWithTag("captcha-image").assertDoesNotExist()
        compose.onNodeWithText("有 1 项认证待完成 · 继续认证").performClick()
        compose.onNodeWithTag("captcha-image").assertIsDisplayed()
    }

    @Test fun nextAttemptCannotShowOldImageOrRetainAnswer() {
        val first = pending()
        val state = mutableStateOf(CoreSnapshot(ready = true, authentication = listOf(first), details = AuthenticationDetails(first, "", "", image())))
        render { HubTheme { AuthenticationPrompt(state.value, load = {}) } }
        compose.onNodeWithTag("authentication-answer").performTextInput("old-answer")
        compose.runOnIdle { state.value = state.value.copy(authentication = listOf(pending("next"))) }
        compose.onNodeWithTag("captcha-image").assertDoesNotExist()
        compose.onNodeWithTag("authentication-answer").assertDoesNotExist()
        compose.onNodeWithText("正在加载验证码…").assertIsDisplayed()
    }
}
