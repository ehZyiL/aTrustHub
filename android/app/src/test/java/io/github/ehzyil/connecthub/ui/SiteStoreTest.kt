package io.github.ehzyil.connecthub.ui

import android.content.Context
import android.content.ContextWrapper
import androidx.test.core.app.ApplicationProvider
import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test
import org.junit.rules.TemporaryFolder
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config
import java.io.File

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [34])
class SiteStoreTest {
    @get:Rule val directory = TemporaryFolder()
    private fun store(): SiteStore = SiteStore(object : ContextWrapper(ApplicationProvider.getApplicationContext<Context>()) {
        override fun getNoBackupFilesDir(): File = directory.root
    })

    @Test fun websiteAddressPreservesExplicitProtocolPortAndPath() {
        assertEquals("http://oa.example:8080/path?q=one", websiteURL(" http://oa.example:8080/path?q=one "))
        assertEquals("https://oa.example/", websiteURL("oa.example/"))
        for (invalid in listOf("", "ftp://oa.example/", "http://user:password@oa.example/", "http://oa.example:99999/",
            "http://oa.example:bad/", "http://oa.example:/", "http://oa.example/\nnext", "http://oa.example\\next", "http:///missing")) {
            assertNull(websiteURL(invalid))
        }
    }

    @Test fun savedShortcutsAndRecentUseSurviveAnotherStoreInstance() {
        val first = store()
        assertTrue(first.read().isEmpty())
        val sites = first.add(emptyList(), "办公", "http://oa.example:8080/", "point")
        first.save(sites)
        val second = store()
        assertEquals(sites, second.read())
        val recent = second.opened(sites, "https://docs.example/", null)
        assertEquals(2, recent.size)
        assertFalse(recent.last().favorite)
        assertTrue(recent.last().lastOpened > 0)
        second.save(recent)
        assertEquals(recent, store().read())
    }

    @Test fun failedReadRefusesWritesAndPreservesOriginalBytes() {
        val file = File(directory.root, "website-shortcuts.json")
        val original = "{incomplete".toByteArray()
        file.writeBytes(original)
        val store = store()
        assertTrue(runCatching { store.read() }.isFailure)
        assertTrue(runCatching { store.save(emptyList()) }.isFailure)
        assertArrayEquals(original, file.readBytes())
    }

    @Test fun recentUseEvictsOldestUnpinnedEntryAndKeepsFavorites() {
        val store = store()
        val sites = (0 until 100).map { SavedSite("$it", "site $it", "https://site$it.example/", "", it == 0, it.toLong()) }
        val next = store.opened(sites, "https://new.example/", null)
        assertEquals(100, next.size)
        assertTrue(next.any { it.id == "0" && it.favorite })
        assertFalse(next.any { it.id == "1" })
        assertEquals(sites.map { it.copy(favorite = true) }, store.opened(sites.map { it.copy(favorite = true) }, "https://new.example/", null))
    }
}
