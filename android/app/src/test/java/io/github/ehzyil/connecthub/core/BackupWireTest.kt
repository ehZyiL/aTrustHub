package io.github.ehzyil.connecthub.core

import org.json.JSONObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config

/**
 * 备份状态解析：Go 侧字段变了要在这里先发现。
 *
 * 走 Robolectric 是因为纯 JVM 单测里的 org.json 是 android.jar 的桩，
 * 一调用就抛 "not mocked"。
 */
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [34])
class BackupWireTest {
    @Test
    fun parsesConfiguredSnapshotWithFiles() {
        val json = JSONObject("""
            {"configured":true,"endpoint":"https://file.example.com/dav/u/webdav","user":"u1",
             "remoteDir":"/connect-hub","busy":false,"message":"已生成","failure":"",
             "rev":7,"lastSyncAt":1765497600000,"points":3,"conflicts":1,
             "snapshots":[{"name":"20261212T193000.enc.json","size":2048,"modTime":"2026-12-12T19:30:00Z"}]}
        """.trimIndent())
        val backup = parseBackupSnapshot(json)!!
        assertTrue(backup.configured)
        assertEquals("https://file.example.com/dav/u/webdav", backup.endpoint)
        assertEquals(7, backup.rev)
        assertEquals(3, backup.points)
        assertEquals(1, backup.conflicts)
        assertEquals(1, backup.snapshots.size)
        assertEquals("20261212T193000.enc.json", backup.snapshots.first().name)
        assertEquals(2048, backup.snapshots.first().size.toInt())
        assertNull(backup.plan)
    }

    @Test
    fun parsesPlanNamesAndFallsBackToId() {
        val json = JSONObject("""
            {"configured":true,"plan":{"source":"WebDAV · connect-hub.enc.json","deviceName":"笔记本",
             "added":[{"id":"a","name":"接入点 A"},{"id":"b","name":""}],
             "removed":[{"id":"c","name":"接入点 C"}],"changed":[],
             "settingsChanged":true,"secretsChanged":2}}
        """.trimIndent())
        val plan = parseBackupSnapshot(json)!!.plan!!
        assertEquals("笔记本", plan.deviceName)
        assertEquals(listOf("接入点 A", "b"), plan.added)
        assertEquals(listOf("接入点 C"), plan.removed)
        assertTrue(plan.settingsChanged)
        assertEquals(2, plan.secretsChanged)
    }

    @Test
    fun missingBackupIsNull() {
        assertNull(parseBackupSnapshot(null))
    }

    @Test
    fun defaultsForEmptyObject() {
        val backup = parseBackupSnapshot(JSONObject("{}"))!!
        assertEquals(false, backup.configured)
        assertEquals(0, backup.snapshots.size)
        assertEquals(0, backup.rev)
    }
}
