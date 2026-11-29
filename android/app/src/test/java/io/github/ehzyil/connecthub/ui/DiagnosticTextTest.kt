package io.github.ehzyil.connecthub.ui

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import java.time.ZoneId
import java.time.ZonedDateTime

class DiagnosticTextTest {
    private val zone = ZoneId.of("Asia/Shanghai")

    private fun at(year: Int, month: Int, day: Int, hour: Int, minute: Int, second: Int): Long =
        ZonedDateTime.of(year, month, day, hour, minute, second, 0, zone).toInstant().toEpochMilli()

    @Test fun knownOperationsAndCodesAreLocalized() {
        assertEquals("上报局域网快照", diagnosticOperationLabel("share.candidates"))
        assertEquals("完成配对", diagnosticOperationLabel("relay.pair.finish"))
        assertEquals("状态已更新", diagnosticCodeLabel("stale"))
        assertEquals("已完成", diagnosticCodeLabel("accepted"))
        // The raw wire value stays available for support.
        assertEquals("状态已更新（stale）", diagnosticCodeText("stale"))
    }

    @Test fun unknownValuesKeepTheirRawForm() {
        assertEquals("custom.op", diagnosticOperationLabel("custom.op"))
        assertEquals("weird_code", diagnosticCodeLabel("weird_code"))
        assertEquals("weird_code", diagnosticCodeText("weird_code"))
    }

    @Test fun onlyTerminalSuccessCodesCountAsSucceeded() {
        for (code in listOf("", "accepted", "completed", "pending")) assertTrue(code, diagnosticSucceeded(code))
        for (code in listOf("stale", "invalid_request", "action_required", "timeout")) assertFalse(code, diagnosticSucceeded(code))
    }

    @Test fun severitySeparatesSelfHealingRacesFromRealFailures() {
        assertEquals(DiagnosticSeverity.SUCCESS, diagnosticSeverity("accepted"))
        assertEquals(DiagnosticSeverity.TRANSIENT, diagnosticSeverity("stale"))
        assertEquals(DiagnosticSeverity.TRANSIENT, diagnosticSeverity("network_transient"))
        assertEquals(DiagnosticSeverity.FAILURE, diagnosticSeverity("invalid_request"))
        assertEquals(DiagnosticSeverity.FAILURE, diagnosticSeverity("action_required"))
    }

    @Test fun everyKnownCodeExplainsWhatToDo() {
        for (code in listOf("stale", "invalid_code", "already_paired", "secrets", "resume_required", "lan_changed",
                "discovery_persist", "pair_rejected", "pair_ack_failed", "storage_locked", "accepted")) {
            assertTrue(code, diagnosticHint(code).isNotBlank())
        }
        // An unknown code gets a generic but actionable hint, never an empty line.
        assertTrue(diagnosticHint("weird_code").contains("导出诊断"))
    }

    @Test fun theCopiedRecordKeepsTheRawWireValues() {
        val text = diagnosticRecordText(1795961462956L, "share.candidates", "invalid_request")
        assertTrue(text.startsWith("1795961462956 · "))
        assertTrue(text.endsWith(" · share.candidates · invalid_request"))
    }

    @Test fun repeatedOperationsCollapseIntoOneGroup() {
        val records = listOf(
            io.github.ehzyil.connecthub.core.SafeDiagnostic(3_000, "point.connect", "network_transient"),
            io.github.ehzyil.connecthub.core.SafeDiagnostic(2_000, "point.connect", "network_transient"),
            io.github.ehzyil.connecthub.core.SafeDiagnostic(1_000, "auth.get", "accepted"),
        )
        val groups = diagnosticGroups(records)
        assertEquals(2, groups.size)
        assertEquals("point.connect", groups[0].operation)
        assertEquals(2, groups[0].count)
        assertEquals(3_000, groups[0].latest.time)
        assertEquals(2_000, groups[0].earliest.time)
        assertEquals("auth.get", groups[1].operation)
        assertEquals(1, groups[1].count)
    }

    @Test fun groupCopyKeepsEveryRawAttemptInTimeOrder() {
        val records = listOf(
            io.github.ehzyil.connecthub.core.SafeDiagnostic(3_000, "point.connect", "network_transient"),
            io.github.ehzyil.connecthub.core.SafeDiagnostic(2_000, "point.connect", "network_transient"),
        )
        val text = diagnosticGroupCopyText(diagnosticGroups(records).single(), records)
        assertEquals("2000 · point.connect · network_transient\n3000 · point.connect · network_transient", text)
    }

    @Test fun severityMarksAreVisibleWithoutColour() {
        assertEquals("", diagnosticSeverityMark("accepted"))
        assertEquals("⚠ ", diagnosticSeverityMark("stale"))
        assertEquals("✕ ", diagnosticSeverityMark("invalid_request"))
    }

    @Test fun timestampsAreReadableAndKeepTheDateForOlderRecords() {
        val now = at(2026, 11, 29, 23, 30, 0)
        assertEquals("22:41:14", diagnosticTimeLabel(at(2026, 11, 29, 22, 41, 14), now, zone))
        assertEquals("11-28 22:41:14", diagnosticTimeLabel(at(2026, 11, 28, 22, 41, 14), now, zone))
    }
}
