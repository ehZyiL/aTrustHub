package io.github.ehzyil.connecthub.ui

import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.luminance
import androidx.compose.ui.semantics.SemanticsActions
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performSemanticsAction
import androidx.compose.ui.text.TextLayoutResult
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [34], qualifiers = "w360dp-h640dp")
@GraphicsMode(GraphicsMode.Mode.NATIVE)
class FormPageThemeTest {
    @get:Rule val compose = createComposeRule()

    @Test fun darkServiceFormBodyTextRemainsReadableOutsideCards() = assertReadable(true)
    @Test fun lightServiceFormBodyTextRemainsReadableOutsideCards() = assertReadable(false)

    private fun assertReadable(darkTheme: Boolean) {
        var background = Color.Unspecified
        compose.setContent { HubTheme(darkTheme) {
            background = MaterialTheme.colorScheme.background
            FormPage("服务详情", {}, footer = {}) { Text("归属标签与服务说明") }
        } }
        val layouts = mutableListOf<TextLayoutResult>()
        compose.onNodeWithText("归属标签与服务说明").performSemanticsAction(SemanticsActions.GetTextLayoutResult) { it(layouts) }
        val foreground = layouts.single().layoutInput.style.color
        val contrast = (maxOf(foreground.luminance(), background.luminance()) + .05f) /
            (minOf(foreground.luminance(), background.luminance()) + .05f)
        assertTrue("Service form body contrast was $contrast ($foreground on $background)", contrast >= 4.5f)
    }
}
