package io.github.ehzyil.connecthub.core

import org.json.JSONObject
import org.junit.Assert.*
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [34])
class AccessEventsTest {
    private fun fixture(): JSONObject = javaClass.classLoader!!.getResourceAsStream("business-events-v1.json")!!.use {
        parseJSON(it.readBytes()) as JSONObject
    }

    @Test fun goContractAndRedactionPreserveOutcomesWithoutTargets() {
        val p = parseAccessPage(fixture())
        val state = mergeAccessPage(AccessSnapshot(), p)
        assertEquals(2, state.events.size)
        assertEquals(1, state.recentFailures().size)
        assertEquals("point-b", state.events.last().actualPointID)
        val safe = accessExport(state.events, false)
        for (value in listOf("portal.example.test", "point-a", "point-b", "portal-rule", "v3")) assertFalse(safe.contains(value))
        assertTrue(safe.contains("refused"))
        val detailed = accessExport(state.events, true)
        assertTrue(detailed.contains("portal.example.test"))
        assertFalse(detailed.contains("portal-rule"))
    }

    @Test fun restartClearReplayAndGapsHaveExplicitSemantics() {
        val p = parseAccessPage(fixture())
        val state = mergeAccessPage(AccessSnapshot(), p)
        assertEquals(state, mergeAccessPage(state, p))
        val newRun = p.copy(runID = "new-run", nextCursor = 0, lastSequence = 0, reset = true, events = emptyList())
        val history = mergeAccessPage(state, newRun)
        assertEquals(2, history.events.size)
        assertTrue(history.recentFailures().isEmpty())
        val cleared = mergeAccessPage(state, p.copy(clearEpoch = 2, reset = true, events = emptyList()))
        assertTrue(cleared.events.isEmpty())
        assertTrue(mergeAccessPage(state, p.copy(gap = true)).gap)
        assertFalse(mergeAccessPage(state.copy(gap = true), p.copy(clearEpoch = 2, events = emptyList())).gap)
        assertTrue(state.copy(ready = false).recentFailures().isEmpty())
    }

    @Test fun parserRejectsSensitiveMalformedAndUnsupportedPayloads() {
        val edits: List<(JSONObject) -> Unit> = listOf(
            { it.put("schemaVersion", 2) },
            { it.getJSONArray("events").getJSONObject(0).put("url", "https://secret/?token=credential") },
            { it.getJSONArray("events").getJSONObject(0).getJSONObject("target").put("host", "portal.test/?token=credential") },
            { it.getJSONArray("events").getJSONObject(0).put("errorCode", "password=secret") },
            { it.getJSONArray("events").getJSONObject(0).put("eventId", "another-run:1") },
            { it.put("nextCursor", 0) },
            { it.getJSONArray("events").getJSONObject(0).put("attemptCount", 9) },
        )
        for (edit in edits) {
            val root = fixture(); edit(root)
            assertThrows(CoreFailure::class.java) { parseAccessPage(root) }
        }
    }

    @Test fun publicTrafficPreservesManagedEvidenceAcrossPagesAndRuns() {
        val source = parseAccessPage(fixture())
        for ((outcome, limit) in listOf("failure" to 200, "recovered" to 50)) {
            val managed = source.events.first { it.outcome == outcome }.copy(sequence = 1, eventID = "fixture-run:1")
            val initial = source.copy(nextCursor = 1, lastSequence = 1, events = listOf(managed))
            for (restart in listOf(false, true)) {
                var state = mergeAccessPage(AccessSnapshot(), initial)
                val run = if (restart) "new-run" else initial.runID
                val public = (2L..(limit * 2L + 1)).map {
                    managed.copy(runID = run, sequence = it, eventID = "$run:$it", managed = false)
                }
                for (chunk in public.chunked(32)) {
                    state = mergeAccessPage(state, initial.copy(runID = run, nextCursor = chunk.last().sequence,
                        lastSequence = public.last().sequence, events = chunk, reset = restart && state.runID != run))
                }
                assertEquals(limit, state.events.size)
                assertEquals(managed, state.events.single { it.managed })
                assertTrue(state.events.zipWithNext().all { (a, b) -> a.sequence < b.sequence })
                val latest = public.last().sequence + 1
                val newManaged = (latest until latest + limit).map {
                    managed.copy(runID = run, sequence = it, eventID = "$run:$it")
                }
                for (chunk in newManaged.chunked(32)) {
                    state = mergeAccessPage(state, initial.copy(runID = run, nextCursor = chunk.last().sequence,
                        lastSequence = newManaged.last().sequence, events = chunk))
                }
                assertEquals(newManaged, state.events)
            }
        }
    }
}
