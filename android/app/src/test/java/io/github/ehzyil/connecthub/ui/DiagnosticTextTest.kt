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

    @Test fun timestampsAreReadableAndKeepTheDateForOlderRecords() {
        val now = at(2026, 11, 29, 23, 30, 0)
        assertEquals("22:41:14", diagnosticTimeLabel(at(2026, 11, 29, 22, 41, 14), now, zone))
        assertEquals("11-28 22:41:14", diagnosticTimeLabel(at(2026, 11, 28, 22, 41, 14), now, zone))
    }
}
