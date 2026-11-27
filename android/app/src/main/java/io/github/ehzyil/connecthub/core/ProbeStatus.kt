package io.github.ehzyil.connecthub.core

import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.asStateFlow

data class ProbeSnapshot(
    val running: Boolean = false,
    val detail: String = "尚未启动平台探针",
    val results: List<String> = emptyList(),
)

// State belongs to the service lifetime. Activity recreation only subscribes.
object ProbeStatus {
    private val mutable = MutableStateFlow(ProbeSnapshot())
    val state = mutable.asStateFlow()

    @Synchronized
    fun publish(running: Boolean, detail: String) {
        mutable.value = mutable.value.copy(running = running, detail = detail)
    }

    @Synchronized
    fun record(result: String) {
        mutable.value = mutable.value.copy(results = (mutable.value.results + result).takeLast(100))
    }
}
