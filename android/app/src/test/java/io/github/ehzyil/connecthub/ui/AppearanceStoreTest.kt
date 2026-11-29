package io.github.ehzyil.connecthub.ui

import androidx.test.core.app.ApplicationProvider
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [34])
class AppearanceStoreTest {
    @Test fun preferenceDefaultsToDarkAndSurvivesReloadInBothDirections() {
        val store = AppearanceStore(ApplicationProvider.getApplicationContext())
        assertTrue(store.darkTheme())
        assertTrue(store.save(false))
        assertFalse(AppearanceStore(ApplicationProvider.getApplicationContext()).darkTheme())
        assertTrue(store.save(true))
        assertTrue(AppearanceStore(ApplicationProvider.getApplicationContext()).darkTheme())
    }
}
