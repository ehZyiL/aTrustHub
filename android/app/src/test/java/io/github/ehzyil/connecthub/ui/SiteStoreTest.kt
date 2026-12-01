package io.github.ehzyil.connecthub.ui

import android.content.Context
import android.content.ContextWrapper
import androidx.test.core.app.ApplicationProvider
import io.github.ehzyil.connecthub.core.*
import org.json.JSONArray
import org.json.JSONObject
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
    private fun context() = object : ContextWrapper(ApplicationProvider.getApplicationContext<Context>()) {
        override fun getNoBackupFilesDir(): File = directory.root
    }
    private fun fixture(name: String) = javaClass.classLoader!!.getResourceAsStream(name)!!.use { it.readBytes() }
    private fun preview(bytes: ByteArray): LibrarySnapshot {
        val file = File(directory.root, "user-library.json")
        file.writeBytes(bytes)
        return readLibraryPreview(file)!!
    }

    @Test fun usesExactlyTheGoURLContract() {
        val examples = JSONArray(String(fixture("url-contract.json")))
        for (i in 0 until examples.length()) {
            val example = examples.getJSONObject(i)
            assertEquals(example.getString("input"), example.getString("output").ifEmpty { null }, websiteURL(example.getString("input")))
        }
    }

    @Test fun readsGoDocumentWithoutChangingSourceOrLocalIdentity() {
        val bytes = fixture("user-library-v1.json")
        val snapshot = preview(bytes)
        assertFalse(snapshot.ready)
        assertEquals(4L, snapshot.revision)
        assertEquals("local-desktop-point", snapshot.sites.single().pointID)
        assertTrue(snapshot.isPinned("local-desktop-point"))
        assertEquals(1796054403000L, snapshot.sites.single().lastOpened)
        assertArrayEquals(bytes, File(directory.root, "user-library.json").readBytes())
    }

    @Test fun unknownVersionFieldsCorruptionAndCapacityAreNotEmptySuccess() {
        val root = JSONObject(String(fixture("user-library-v1.json")))
        for (invalid in listOf("{bad".toByteArray(), root.toString().replace("\"schemaVersion\":1", "\"schemaVersion\":2").toByteArray(),
            JSONObject(root.toString()).put("newField", 1).toString().toByteArray(), ByteArray(LIBRARY_BYTES + 1))) {
            assertTrue(runCatching { preview(invalid) }.isFailure)
            assertArrayEquals(invalid, File(directory.root, "user-library.json").readBytes())
        }
    }

    @Test fun zeroTimestampHistoryRemainsRecentWithoutInventingTime() {
        val root = JSONObject(String(fixture("user-library-v1.json")))
        root.getJSONObject("local").getJSONArray("recents").getJSONObject(0).put("lastOpenedAt", 0)
        val site = preview(root.toString().toByteArray()).sites.single()
        assertEquals(0L, site.lastOpened)
        assertTrue(site.hasRecent)
    }

    @Test fun legacyImportCopiesOnlyPinAndPreservesAtomicBackup() {
        val ctx = context()
        val bytes = """{"schema":1,"sites":[{"id":"legacy","name":"旧网站","url":"https://old.test","favorite":true,"lastOpened":42}]}""".toByteArray()
        val backup = File(directory.root, "website-shortcuts.json.bak")
        backup.writeBytes(bytes)
        File(directory.root, "website-shortcuts.json").writeText("{interrupted")
        ctx.getSharedPreferences("hub-presentation", Context.MODE_PRIVATE).edit().putString("pinned-point", "p1").putString("unrelated", "not-exported").commit()
        val source = JSONObject(String(legacyLibrary(ctx)))
        assertEquals("p1", source.getString("pinnedPoint"))
        assertFalse(source.has("unrelated"))
        assertArrayEquals(bytes, backup.readBytes())
        assertEquals("{interrupted", File(directory.root, "website-shortcuts.json").readText())
    }

    @Test fun pagesPinOneRevisionAndRejectCrossPageChanges() {
        val root = JSONObject(String(fixture("user-library-v1.json")))
        var requests = 0
        fun page(request: JSONObject): JSONObject {
            requests++
            val collection = request.getString("collection")
            val section = if (collection in listOf("sites", "pointPreferences")) "shared" else "local"
            val entries = root.getJSONObject(section).getJSONArray(collection)
            if (requests > 1) assertEquals(4L, request.getLong("revision"))
            return JSONObject().put("schemaVersion", 1).put("revision", 4).put("collection", collection).put("entries", entries)
                .put("nextCursor", entries.length()).put("total", entries.length()).put("hasMore", false)
        }
        val result = readLibraryPages(::page, true)
        assertEquals(4, requests)
        assertEquals(preview(fixture("user-library-v1.json")).sites, result.sites)
        requests = 0
        assertTrue(runCatching { readLibraryPages({ request -> page(request).put("revision", if (requests == 2) 5 else 4) }, true) }.isFailure)
    }

    @Test fun mutationIntentsKeepRecentAndSavedSemanticsSeparate() {
        val recent = LibrarySite("recent", "临时网站", "https://portal.test/", "", false, 42, siteID = "", saved = false)
        val favorite = LibraryMutation("site.upsert", recent.copy(favorite = true)).payload()
        assertEquals("", favorite.getString("id"))
        assertFalse(favorite.has("lastOpened"))
        val opened = LibraryMutation("recent.opened", recent, actionID = "action", openedAt = 42).payload()
        assertEquals("action", opened.getString("actionId"))
        assertEquals("", opened.getString("siteId"))
        assertFalse(opened.has("favorite"))
        val clear = LibraryMutation("recent.clear").payload()
        assertEquals(1, clear.length())
    }

    @Test fun historicalPointBindingsUseSharedByteLimitInsteadOfAnAndroidRowLimit() {
        val count = 16385
        var requests = 0
        val result = readLibraryPages({ request ->
            requests++
            val collection = request.getString("collection")
            val cursor = request.getInt("cursor")
            val total = if (collection == "pointBindings") count else 0
            val next = minOf(cursor + 32, total)
            val entries = JSONArray()
            for (index in cursor until next) entries.put(JSONObject().put("pointRef", "historical-$index"))
            JSONObject().put("schemaVersion", 1).put("revision", 1).put("collection", collection).put("entries", entries)
                .put("nextCursor", next).put("total", total).put("hasMore", next < total)
        }, true)
        assertEquals(1L, result.revision)
        assertTrue(result.sites.isEmpty())
        assertTrue(result.pins.isEmpty())
        assertEquals((count + 31) / 32 + 3, requests)
    }

    @Test fun multiplePinsSortByTimeThenStableReferenceAndPreserveRest() {
        val snapshot = LibrarySnapshot(pins = listOf(LibraryPin("a", "p2", 2), LibraryPin("b", "p1", 1)))
        val points = listOf("p0", "p1", "p2", "p3").map { PointStatus(it, it, "easyconnect", "offline", 0, "", false) }
        assertEquals(listOf("p2", "p1", "p0", "p3"), snapshot.ordered(points).map { it.id })
    }
}
