package io.github.ehzyil.connecthub.ui

import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ColumnScope
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.RowScope
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.ArrowBack
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Scaffold
import androidx.compose.material3.Shapes
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.Typography
import androidx.compose.material3.TopAppBar
import androidx.compose.material3.TopAppBarDefaults
import androidx.compose.material3.darkColorScheme
import androidx.compose.material3.lightColorScheme
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.compose.ui.window.Dialog
import androidx.compose.ui.window.DialogProperties
import androidx.compose.ui.window.SecureFlagPolicy

internal object HubColors {
    val Canvas: Color @Composable get() = MaterialTheme.colorScheme.background
    val Glass: Color @Composable get() = MaterialTheme.colorScheme.surface
    val Elevated: Color @Composable get() = MaterialTheme.colorScheme.surfaceContainerHigh
    val Heading: Color @Composable get() = MaterialTheme.colorScheme.onSurface
    val Text: Color @Composable get() = MaterialTheme.colorScheme.onBackground
    val Muted: Color @Composable get() = MaterialTheme.colorScheme.onSurfaceVariant
    val Edge: Color @Composable get() = MaterialTheme.colorScheme.outlineVariant
    val Wash: Color @Composable get() = MaterialTheme.colorScheme.onSurface.copy(alpha = .06f)
    // Warning is deliberately not colorScheme.primary: in the dark theme primary
    // equals onBackground, so an "emphasis" colour would be invisible.
    val Warning: Color @Composable get() = if (LocalDarkTheme.current) Color(0xFFF5C451) else Color(0xFF9A6A00)
    val Violet = Color(0xFF663AF3)
}

private val LocalDarkTheme = staticCompositionLocalOf { true }
private val DarkColors = darkColorScheme(
    primary = Color(0xFFD1E4FA), onPrimary = Color(0xFF05060F),
    primaryContainer = Color(0xFF191E2A), onPrimaryContainer = Color(0xFFD8ECF8),
    secondary = Color(0xFFC7D3EA), onSecondary = Color(0xFF05060F),
    secondaryContainer = Color(0xFF252D3D), onSecondaryContainer = Color(0xFFD8ECF8),
    tertiary = Color(0xFFD1E4FA),
    background = Color(0xFF05060F), onBackground = Color(0xFFD1E4FA),
    surface = Color(0xFF10141F), onSurface = Color(0xFFD8ECF8),
    surfaceVariant = Color(0xFF191E2A), onSurfaceVariant = Color(0xFF9DA7BA),
    surfaceContainerLowest = Color(0xFF05060F), surfaceContainerLow = Color(0xFF10141F),
    surfaceContainer = Color(0xFF10141F), surfaceContainerHigh = Color(0xFF191E2A),
    surfaceContainerHighest = Color(0xFF232B39),
    outline = Color(0x3DBAD7F7), outlineVariant = Color(0x1FBAD7F7),
    surfaceTint = Color.Transparent,
)

private val LightColors = lightColorScheme(
    primary = Color(0xFF334B6B), onPrimary = Color.White,
    primaryContainer = Color(0xFFE4EBF5), onPrimaryContainer = Color(0xFF162437),
    secondary = Color(0xFF465C79), onSecondary = Color.White,
    secondaryContainer = Color(0xFFE4EBF5), onSecondaryContainer = Color(0xFF162437),
    tertiary = Color(0xFF334B6B),
    background = Color(0xFFF5F7FB), onBackground = Color(0xFF24334A),
    surface = Color.White, onSurface = Color(0xFF162437),
    surfaceVariant = Color(0xFFEDF1F7), onSurfaceVariant = Color(0xFF5B687B),
    surfaceContainerLowest = Color(0xFFF5F7FB), surfaceContainerLow = Color.White,
    surfaceContainer = Color.White, surfaceContainerHigh = Color(0xFFEDF1F7),
    surfaceContainerHighest = Color(0xFFE4EBF5),
    outline = Color(0xFF7C8BA1), outlineVariant = Color(0x26445B78),
    surfaceTint = Color.Transparent,
)

private fun type(size: Int, height: Int, weight: FontWeight = FontWeight.Normal) = TextStyle(
    fontFamily = FontFamily.SansSerif, fontWeight = weight, fontSize = size.sp, lineHeight = height.sp,
)
private val HubTypography = Typography(
    headlineLarge = type(32, 40, FontWeight.Medium), headlineMedium = type(28, 36, FontWeight.Medium),
    headlineSmall = type(24, 32, FontWeight.Medium), titleLarge = type(22, 30, FontWeight.Medium),
    titleMedium = type(18, 26, FontWeight.Medium), titleSmall = type(15, 22, FontWeight.Medium),
    bodyLarge = type(16, 24), bodyMedium = type(14, 22), bodySmall = type(12, 18),
    labelLarge = type(14, 20, FontWeight.Medium), labelMedium = type(12, 18, FontWeight.Medium),
    labelSmall = type(11, 16, FontWeight.Medium),
)

@Composable
fun HubTheme(darkTheme: Boolean = true, content: @Composable () -> Unit) {
    CompositionLocalProvider(LocalDarkTheme provides darkTheme) { MaterialTheme(
        colorScheme = if (darkTheme) DarkColors else LightColors,
        typography = HubTypography,
        shapes = Shapes(extraSmall = RoundedCornerShape(6.dp), small = RoundedCornerShape(6.dp),
            medium = RoundedCornerShape(16.dp), large = RoundedCornerShape(16.dp), extraLarge = RoundedCornerShape(16.dp)),
        content = content,
    ) }
}

@Composable
internal fun HubBackdrop(content: @Composable () -> Unit) {
    val glowColor = MaterialTheme.colorScheme.primary.copy(alpha = if (LocalDarkTheme.current) .08f else .04f)
    val gridColor = HubColors.Text.copy(alpha = .025f)
    Box(Modifier.fillMaxSize().background(HubColors.Canvas)) {
        Canvas(Modifier.fillMaxSize()) {
            val glow = Brush.radialGradient(listOf(glowColor, Color.Transparent),
                center = Offset(size.width * .65f, 0f), radius = size.width * 1.2f)
            drawRect(glow)
            val step = 48.dp.toPx()
            var x = 0f
            while (x < size.width) {
                drawLine(gridColor, Offset(x, 0f), Offset(x, size.height), 1f)
                x += step
            }
            var y = 0f
            while (y < size.height) {
                drawLine(gridColor, Offset(0f, y), Offset(size.width, y), 1f)
                y += step
            }
        }
        content()
    }
}

@Composable
internal fun GlassPanel(modifier: Modifier = Modifier, content: @Composable ColumnScope.() -> Unit) {
    Surface(modifier.fillMaxWidth(), shape = RoundedCornerShape(16.dp), color = HubColors.Glass,
        border = BorderStroke(1.dp, Brush.verticalGradient(listOf(HubColors.Heading.copy(alpha = .18f), HubColors.Edge, HubColors.Edge.copy(alpha = .06f))))) {
        Column(Modifier.background(Brush.verticalGradient(listOf(HubColors.Wash, Color.Transparent)))
            .padding(20.dp), verticalArrangement = Arrangement.spacedBy(16.dp), content = content)
    }
}

@Composable
internal fun SectionCard(title: String, description: String = "", content: @Composable ColumnScope.() -> Unit) {
    GlassPanel {
        Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
            Text(title, style = MaterialTheme.typography.titleSmall, color = HubColors.Heading)
            if (description.isNotEmpty()) Text(description, style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.onSurfaceVariant)
        }
        content()
    }
}

@Composable
internal fun HubButton(onClick: () -> Unit, modifier: Modifier = Modifier, enabled: Boolean = true,
                       authentication: Boolean = false, content: @Composable RowScope.() -> Unit) {
    Button(onClick, modifier.heightIn(min = 48.dp), enabled = enabled, shape = CircleShape,
        border = if (authentication) null else BorderStroke(1.dp, HubColors.Edge),
        colors = ButtonDefaults.buttonColors(containerColor = if (authentication) HubColors.Violet else MaterialTheme.colorScheme.surfaceContainerHighest,
            contentColor = if (authentication) Color.White else HubColors.Text,
            disabledContainerColor = HubColors.Wash, disabledContentColor = HubColors.Muted.copy(alpha = .5f)),
        elevation = null, content = content)
}

@Composable
internal fun PageHeading(eyebrow: String, title: String, description: String) {
    Column(Modifier.padding(top = 8.dp, bottom = 8.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
        Text(eyebrow, style = MaterialTheme.typography.labelSmall.copy(fontFamily = FontFamily.Monospace, letterSpacing = 2.sp),
            color = HubColors.Muted)
        Text(title, style = MaterialTheme.typography.headlineMedium.copy(brush = Brush.verticalGradient(
            listOf(HubColors.Heading, if (LocalDarkTheme.current) Color(0xFF98C0EF) else Color(0xFF465F83)))))
        Text(description, style = MaterialTheme.typography.bodyMedium, color = HubColors.Muted)
    }
}

@Composable
internal fun StatusBadge(label: String) {
    Surface(shape = RoundedCornerShape(6.dp), color = HubColors.Wash, border = BorderStroke(1.dp, HubColors.Edge)) {
        Text(label, Modifier.padding(horizontal = 8.dp, vertical = 4.dp), style = MaterialTheme.typography.labelSmall,
            color = HubColors.Text)
    }
}

/** Full width fields, a scrollable body, and actions that remain above the IME. */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
internal fun FormPage(title: String, dismiss: () -> Unit, footer: @Composable () -> Unit, content: @Composable ColumnScope.() -> Unit) {
    Dialog(dismiss, properties = DialogProperties(usePlatformDefaultWidth = false, securePolicy = SecureFlagPolicy.SecureOn)) {
        HubBackdrop { Scaffold(
            modifier = Modifier.fillMaxSize().imePadding(),
            containerColor = Color.Transparent,
            contentColor = MaterialTheme.colorScheme.onBackground,
            topBar = {
                TopAppBar(colors = TopAppBarDefaults.topAppBarColors(containerColor = Color.Transparent),
                    title = { Text(title, style = MaterialTheme.typography.titleMedium) }, navigationIcon = {
                    IconButton(onClick = dismiss) { Icon(Icons.AutoMirrored.Filled.ArrowBack, "返回") }
                })
            },
            bottomBar = {
                Row(Modifier.fillMaxWidth().background(HubColors.Canvas).padding(horizontal = 20.dp, vertical = 12.dp), horizontalArrangement = Arrangement.Center) {
                    Column(Modifier.widthIn(max = 600.dp).fillMaxWidth()) { footer() }
                }
            },
        ) { padding ->
            Column(Modifier.padding(padding).fillMaxSize().verticalScroll(rememberScrollState()).padding(20.dp),
                horizontalAlignment = Alignment.CenterHorizontally) {
                Column(Modifier.widthIn(max = 600.dp).fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(18.dp), content = content)
            }
        } }
    }
}
