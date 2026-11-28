package io.github.ehzyil.connecthub.ui

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertThrows
import org.junit.Rule
import org.junit.Test
import org.junit.rules.TemporaryFolder
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config
import java.io.File

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [34])
class PointPreviewsTest {
    @get:Rule val temporary = TemporaryFolder()

    @Test fun readsOnlyDisplayIdentityWithoutInferringSessionOrCredentials() {
        val file = temporary.newFile()
        file.writeText("""{"points":[{"id":"fixture","name":"已有连接","protocol":"easyconnect","password":"fixture-secret","username":"fixture-user"}]}""")
        val original = file.readBytes()
        val point = readPointPreviews(file).single()
        assertEquals("已有连接", point.name)
        assertEquals("offline", point.state)
        assertFalse(point.passwordAvailable)
        assertEquals(0L, point.generation)
        assertEquals(original.toList(), file.readBytes().toList())
    }

    @Test fun missingConfigurationDoesNotCreateAFile() {
        val file = File(temporary.root, "missing.json")
        assertEquals(emptyList<Any>(), readPointPreviews(file))
        assertFalse(file.exists())
    }

    @Test fun corruptConfigurationIsPreservedAndReported() {
        val file = temporary.newFile()
        file.writeText("{corrupt")
        assertThrows(Exception::class.java) { readPointPreviews(file) }
        assertEquals("{corrupt", file.readText())
    }

    @Test fun duplicatePointIdentitiesAreRejected() {
        val file = temporary.newFile()
        file.writeText("""{"points":[{"id":"fixture","protocol":"atrust"},{"id":"fixture","protocol":"easyconnect"}]}""")
        assertThrows(Exception::class.java) { readPointPreviews(file) }
    }
}
