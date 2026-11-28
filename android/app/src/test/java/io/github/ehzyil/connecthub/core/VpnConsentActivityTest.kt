package io.github.ehzyil.connecthub.core

import android.app.Application
import androidx.test.core.app.ApplicationProvider
import io.github.ehzyil.connecthub.VpnConsentTestActivity
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.Robolectric
import org.robolectric.RobolectricTestRunner
import org.robolectric.Shadows.shadowOf
import org.robolectric.annotation.Config

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [34])
class VpnConsentActivityTest {
    @Test fun consentWindowDoesNotStartTheConfiguredCoreOrChangeConnectionState() {
        val before = CoreStatus.state.value
        Robolectric.buildActivity(VpnConsentTestActivity::class.java).setup().use {
            assertEquals(before, CoreStatus.state.value)
            assertNull(shadowOf(ApplicationProvider.getApplicationContext<Application>()).nextStartedService)
        }
    }
}
