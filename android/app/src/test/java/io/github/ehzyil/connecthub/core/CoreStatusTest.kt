package io.github.ehzyil.connecthub.core

import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test

class CoreStatusTest {
    @Test fun recoveryFailuresBeforeControllerAttachAppearInDiagnosticsOnce() {
        CoreStatus.recovery("stopped", "", "", 0, false)
        val before = CoreStatus.state.value.diagnostics.size
        CoreStatus.recovery("failedProtected", "startup", "receipt_missing", 0, true, failure = "receipt_missing")
        CoreStatus.recovery("failedProtected", "startup", "receipt_missing", 0, true, failure = "receipt_missing")
        val records = CoreStatus.state.value.diagnostics
        assertEquals(before + 1, records.size)
        assertEquals("core.recovery", records.last().operation)
        assertEquals("receipt_missing", records.last().code)
        CoreStatus.recovery("stopped", "", "", 0, false)
    }

    @Test fun platformFailuresAreRecordedWithoutRawExceptionMessages() {
        CoreStatus.recordDiagnostic("platform.probe", "native_missing")
        assertEquals("platform.probe", CoreStatus.state.value.diagnostics.last().operation)
        assertEquals("native_missing", CoreStatus.state.value.diagnostics.last().code)
    }

    @Test fun latestRecoveryFailureIsIndependentOfHistoricalFirstCause() {
        CoreStatus.recovery("stopped", "", "", 0, false)
        CoreStatus.recovery("failedProtected", "first", "receipt_missing", 0, true, failure = "receipt_missing")
        val before = CoreStatus.state.value.diagnostics.size
        CoreStatus.recovery("running", "recovered", "receipt_missing", 0, true)
        assertEquals("", CoreStatus.state.value.recoveryFailure)
        assertEquals(before, CoreStatus.state.value.diagnostics.size)
        CoreStatus.recovery("failedProtected", "new failure", "receipt_missing", 0, true, failure = "storage_corrupt")
        assertEquals("receipt_missing", CoreStatus.state.value.firstFailure)
        assertEquals("storage_corrupt", CoreStatus.state.value.recoveryFailure)
        assertEquals("storage_corrupt", CoreStatus.state.value.diagnostics.last().code)
        CoreStatus.recovery("stopped", "", "", 0, false)
    }

    @Test fun pointFailuresAreLoggedOncePerStateTransition() {
        val connecting = PointStatus("point", "Gateway", "easyconnect", "connecting", 7, "", false)
        val failed = connecting.copy(state = "error", hasError = true, failureCode = "gateway_certificate")

        assertEquals(listOf(SafeDiagnostic(123, "point.connect", "gateway_certificate")),
            pointFailureDiagnostics(listOf(connecting), listOf(failed), 123))
        assertTrue(pointFailureDiagnostics(listOf(failed), listOf(failed), 124).isEmpty())
        assertEquals("gateway_certificate", pointFailureDiagnostics(listOf(failed), listOf(failed.copy(generation = 8)), 125).single().code)
    }
}
