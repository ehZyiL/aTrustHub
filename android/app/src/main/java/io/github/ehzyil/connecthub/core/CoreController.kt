package io.github.ehzyil.connecthub.core

import android.content.Context
import android.os.ParcelFileDescriptor
import io.github.ehzyil.connecthub.network.LanMonitor
import io.github.ehzyil.connecthub.network.LanMulticast
import io.github.ehzyil.connecthub.network.LanSnapshot
import io.github.ehzyil.connecthub.network.PhysicalNetwork
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.withContext
import org.json.JSONArray
import org.json.JSONObject
import java.io.Closeable
import java.io.File
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicInteger
import io.github.ehzyil.connecthub.recovery.RecoveryIntent

internal class CoreController(
    context: Context,
    private val host: MemoryHost,
    private val guards: GuardManifest,
    private val recovery: RecoveryIntent,
    private val establish: (TunPlan) -> ParcelFileDescriptor,
    private val authenticationChanged: (Int) -> Unit,
    private val failed: (String) -> Unit,
) : Closeable {
    private val context = context.applicationContext
    private val lifetime = CoroutineScope(SupervisorJob() + Dispatchers.IO)
    private val commands = Mutex()
    private val scheduledCommands = AtomicInteger()
    private val closed = AtomicBoolean()
    private val accepting = AtomicBoolean(true)
    private val resourceLock = Any()
    @Volatile private var process: CoreProcess? = null
    private var poll: Job? = null
    private var configuration = JSONObject()
    private var revision = 0L
    private var points = emptyList<PointStatus>()
    private var network: PhysicalNetwork? = null
    @Volatile private var lan: LanMonitor? = null
    @Volatile private var lanJob: Job? = null
    @Volatile private var multicast: LanMulticast? = null
    private var captureSignature = ""
    private var captureFailedAt = ""
    private var desiredCaptureVersion = ""
    private var pendingCount = 0
    private var userLibrary = LibrarySnapshot()
    private var libraryFailure = false
    private var lastAccessPoll = 0L
    // captureRetry retries an automatic capture that raced a configuration write
    // (the core refuses a plan built under a superseded revision).
    private var captureRetry = false

    init { CoreStatus.attach(this) }

    suspend fun start(policy: PhysicalNetwork) = withContext(Dispatchers.IO) {
        requireCore(!closed.get() && accepting.get(), "core_stopped")
        network = policy
        val receipt = NativeReceipt.verify(context)
        val started = CoreProcess(receipt, File(context.noBackupFilesDir, "app-core"), policy.epoch, policy.dns, host) { fail(it) }
        val adopted = synchronized(resourceLock) {
            if (closed.get() || !accepting.get()) false else { process = started; true }
        }
        if (!adopted) {
            started.abort()
            started.close()
            throw CoreFailure("core_stopped")
        }
        commands.withLock {
            requireCore(accepting.get() && !closed.get(), "core_stopped")
            refreshConfig()
            // LAN candidates are a host fact, not a core setting: report the
            // current snapshot before the first share operation can run.
            val monitor = LanMonitor(context)
            val lock = LanMulticast(context)
            synchronized(resourceLock) {
                if (closed.get() || !accepting.get()) { monitor.close(); lock.close() } else { lan = monitor; multicast = lock }
            }
            lanJob = lifetime.launch { monitor.state.collect { reportCandidates(it) } }
            reportCandidates(monitor.state.value)
            refreshSnapshot(false)
            // A recovered core has no authorization. Reinstall history with
            // no sessions, then let Manager authenticate the explicit intents.
            recovery.applications?.let { captureInternal(it) }
            val scopes = configuredScopes()
            for (id in recovery.desired(scopes)) {
                val point = points.firstOrNull { it.id == id } ?: continue
                core().request("point.connect", scope = CoreScope(pointID = id, generation = point.generation, revision = revision))
            }
        }
        synchronized(resourceLock) {
            requireCore(accepting.get() && !closed.get(), "core_stopped")
            CoreStatus.update(this@CoreController) { it.copy(ready = true, detail = "应用核心已就绪；接管启用后将随资源变化自动更新") }
        }
        poll = lifetime.launch {
            while (accepting.get()) {
                delay(1500)
                try {
                    commands.withLock { refreshSnapshot(); refreshAccessSafely() }
                } catch (_: CancellationException) {
                    return@launch
                } catch (failure: Throwable) {
                    fail((failure as? CoreFailure)?.code ?: "snapshot_failed")
                    return@launch
                }
            }
        }
    }

    private fun core() = process ?: throw CoreFailure("core_unavailable")

    private fun refreshAccessSafely() {
        val supported = core().accessCapable
        CoreStatus.update(this) { it.copy(access = it.access.copy(supported = supported)) }
        if (!supported || !CoreStatus.accessForeground) return
        val now = android.os.SystemClock.elapsedRealtime()
        if (now - lastAccessPoll < 3000) return
        lastAccessPoll = now
        try {
            // Bound each poll to four pages, yielding the command mutex between polls.
            for (i in 0 until 4) {
                val old = CoreStatus.state.value.access
                val request = JSONObject().put("runId", old.runID).put("clearEpoch", old.clearEpoch).put("cursor", old.cursor).put("limit", 32)
                val page = parseAccessPage(core().request("access.page", request).getJSONObject("payload"))
                requireCore(page.runID == core().runID, "access_invalid")
                CoreStatus.update(this) { it.copy(access = mergeAccessPage(it.access, page)) }
                if (!page.hasMore) break
                requireCore(page.reset || page.nextCursor > old.cursor, "access_invalid")
            }
        } catch (failure: Throwable) {
            if (failure is CancellationException) throw failure
            val code = (failure as? CoreFailure)?.code ?: "access_invalid"
            CoreStatus.update(this) { it.copy(access = it.access.copy(ready = false, code = code)) }
        }
    }

    fun clearAccess(): String = submit("access.clear") {
        requireCore(core().accessCapable, "access_unsupported")
        val old = CoreStatus.state.value.access
        val page = parseAccessPage(core().request("access.clear", JSONObject().put("runId", old.runID).put("clearEpoch", old.clearEpoch)).getJSONObject("payload"))
        requireCore(page.runID == core().runID, "access_invalid")
        CoreStatus.update(this) { it.copy(access = mergeAccessPage(AccessSnapshot(), page)) }
    }
    private fun readResponse(operation: String): JSONObject {
        val response = core().request(operation).getJSONObject("payload")
        val bytes = core().readObject(ObjectDescriptor.from(response.getJSONObject("object")))
        return parseJSON(bytes, MAX_OBJECT) as JSONObject
    }

    private fun refreshConfig() {
        val response = readResponse("config.get")
        configuration = response.getJSONObject("config")
        if (configuration.isNull("points")) configuration.put("points", JSONArray())
        revision = response.integer("revision")
        requireCore(revision > 0)
        host.updateScopes(configuration)
        recovery.reconcile(configuredScopes())
        CoreStatus.update(this) { it.copy(config = configuration.toString(2), revision = revision) }
    }

    private fun configuredScopes(): List<SessionKey> {
        val list = configuration.getJSONArray("points")
        return (0 until list.length()).map { SessionKey.point(list.getJSONObject(it)) }
    }

    private fun signature() = desiredCaptureVersion

    private fun refreshSnapshot(updateCapture: Boolean = true) {
        val snapshot = readResponse("snapshot.get")
        val configStatus = snapshot.getJSONObject("config")
        val desired = configStatus.integer("desiredRevision")
        var configurationChanged = false
        if (desired != revision) {
            refreshConfig()
            configurationChanged = true
        }
        // A capture plan pins the applied configuration revision. Re-applying it
        // in the same round as a configuration write (a share operation, an
        // editor save) is refused as stale until the core has applied the new
        // revision, so that round is skipped instead of poisoning the retry
        // budget.
        val configurationApplied = !configurationChanged && configStatus.text("state") == "applied" &&
            configStatus.integer("appliedRevision") == revision && desired == revision
        val list = snapshot.getJSONArray("points")
        requireCore(list.length() <= 64)
        val nextPoints = (0 until list.length()).map { index ->
            val point = list.getJSONObject(index)
            val passwordAvailable = host.passwordAvailable(point.text("id"))
            PointStatus(point.text("id"), point.text("name"), point.text("protocol"), point.text("state"),
                point.integer("generation"), point.text("resourceVersion", ""), point.getBoolean("hasError"),
                host.policy(point.text("id")).first, host.policy(point.text("id")).second,
                host.storageFailure(point.text("id")), point.text("failureCode", ""), point.text("recoveryState", ""),
                point.integer("recoveryAttempt", 0).toInt(), point.text("firstFailure", ""), passwordAvailable)
        }
        pointFailureDiagnostics(points, nextPoints, System.currentTimeMillis()).forEach { diagnostic(it.operation, it.code) }
        points = nextPoints
        val pending = snapshot.getJSONArray("pendingAuthentication")
        requireCore(pending.length() <= 8)
        val authentication = (0 until pending.length()).map { index ->
            val value = pending.getJSONObject(index)
            val scope = value.getJSONObject("scope")
            AuthenticationStatus(value.text("id"), scope.text("pointId"), scope.text("attemptId"), scope.integer("gatewayGeneration"),
                value.text("kind"), value.integer("expiresAt"))
        }
        if (pendingCount != authentication.size) {
            pendingCount = authentication.size
            authenticationChanged(pendingCount)
        }
        val tun = snapshot.getJSONObject("tun")
        desiredCaptureVersion = tun.text("desiredVersion")
        requireCore(desiredCaptureVersion.matches(Regex("[a-f0-9]{64}")), "invalid_snapshot")
        val share = snapshot.optJSONObject("share")?.let { parseShare(it) }
        val relayState = snapshot.optJSONObject("relay")?.let { runCatching { parseRelayState(it) }.getOrNull() }
        refreshLibrarySafely(snapshot.optJSONObject("library"))
        CoreStatus.update(this) { current ->
            val selection = recovery.applications ?: ApplicationSelection()
            current.copy(points = points, authentication = authentication,
                applicationMode = selection.mode, packages = selection.packages,
                captureConfigured = recovery.applications != null,
                serviceProbe = current.serviceProbe?.takeIf { probe -> probe.revision == revision && points.any { it.id == probe.pointID && it.state == "online" && it.generation == probe.generation && it.resourceVersion == probe.version } },
                servicePages = current.servicePages.filter { (id, page) -> page.revision == revision && points.any { it.id == id && it.state == "online" && it.generation == page.generation && it.resourceVersion == page.version } },
                details = current.details?.takeIf { it.pending in authentication },
                resources = current.resources?.takeIf { page -> page.revision == revision && points.any { it.id == page.pointID && it.generation == page.generation && it.resourceVersion == page.version } },
                tunState = tun.text("state"), tunFailure = tun.text("failure", ""),
                share = share?.let { newerShare(current.share, it) } ?: current.share,
                relaySupported = process?.relayCapable == true,
                relay = relayState ?: current.relay,
                shareSupported = process?.shareCapable == true,
                backup = parseBackupSnapshot(snapshot.optJSONObject("backup")) ?: current.backup,
                shareCode = if (share?.view?.running == true) current.shareCode else "")
        }
        share?.let { syncMulticast(it, relayState?.discovery?.browsing == true) }
        val signature = signature()
        val captureWanted = signature != captureSignature && signature != captureFailedAt
        if (updateCapture && configurationApplied && recovery.applications != null && (captureWanted || captureRetry)) {
            captureRetry = false
            try { captureInternal(recovery.applications!!) } catch (failure: Throwable) {
                val code = (failure as? CoreFailure)?.code ?: "capture_failed"
                // A stale revision resolves after the next apply: retry instead
                // of suppressing the automatic capture until the user intervenes.
                if (code == "stale") captureRetry = true else captureFailedAt = signature()
                diagnostic("vpn.capture.automatic", code)
                CoreStatus.update(this) { it.copy(captureFailure = code, lastResult = "自动更新接管失败：$code；当前接口保留，需重试") }
            }
        }
    }

    // reportCandidates forwards one complete LAN snapshot. A stale answer means
    // the host raced a generation change and is expected; anything else is
    // recorded once as a safe diagnostic code.
    private suspend fun reportCandidates(snapshot: LanSnapshot) {
        val current = process ?: return
        if (!current.shareCapable) return
        // Generation 0 is the monitor's pre-first-callback state: nothing has been
        // observed yet, so there is no snapshot to publish (the core requires a
        // real generation and would refuse it).
        if (snapshot.generation == 0L) return
        val candidates = JSONArray()
        snapshot.candidates.forEach { candidate ->
            candidates.put(JSONObject().put("handle", candidate.handle).put("interface", candidate.interfaceName)
                .put("ipv4", candidate.ipv4).put("prefix", candidate.prefix))
        }
        val payload = JSONObject().put("runId", current.runID).put("generation", snapshot.generation).put("candidates", candidates)
        try {
            val response = current.request("share.candidates", payload, timeoutMS = 8000).getJSONObject("payload")
            applyShareReply(response)
            CoreStatus.update(this) { it.copy(shareSupported = true) }
        } catch (failure: CancellationException) {
            throw failure
        } catch (failure: Throwable) {
            val code = (failure as? CoreFailure)?.code ?: "share_candidates_failed"
            if (code in setOf("stale", "core_closed", "core_stopped", "canceled")) return
            // A LAN snapshot the core cannot accept means this core can no longer
            // be trusted to serve the right network: terminate it and let the
            // recovery coordinator rebuild (the new core starts paused).
            diagnostic("share.candidates", code)
            fail(code)
        }
    }

    // applyShareReply applies the share/revision part of any share answer. It
    // never stores the code: only share.code does that, explicitly.
    private fun applyShareReply(payload: JSONObject) {
        val share = payload.optJSONObject("share")?.let { parseShare(it) } ?: return
        syncMulticast(share)
        CoreStatus.update(this) { current ->
            val next = newerShare(current.share, share)
            current.copy(share = next, shareSupported = true,
                shareCode = if (next.view.running) current.shareCode else "")
        }
    }

    // syncMulticast holds the Wi-Fi multicast lock exactly while a running share
    // publishes **or** the receiver browses. A stopped, paused or discovery-off
    // share and a closed browse page release it.
    private fun syncMulticast(share: ShareSnapshot, browsing: Boolean = CoreStatus.state.value.relay.discovery.browsing) {
        val lock = multicast ?: return
        val wanted = multicastWanted(share, browsing)
        if (!lock.sync(wanted) || lock.failure.isNotEmpty()) {
            val failure = lock.failure
            CoreStatus.update(this) { current -> current.copy(share = current.share.copy(multicastFailure = failure)) }
        } else {
            CoreStatus.update(this) { current -> if (current.share.multicastFailure.isEmpty()) current
                else current.copy(share = current.share.copy(multicastFailure = "")) }
        }
    }

    private fun diagnostic(operation: String, code: String) {
        CoreStatus.update(this) { it.copy(diagnostics = (it.diagnostics + SafeDiagnostic(System.currentTimeMillis(), operation, code)).takeLast(200)) }
    }

    // Library failures never stop connections or capture. No Kotlin write fallback.
    private fun refreshLibrarySafely(status: JSONObject?) {
        if (!core().libraryCapable) {
            CoreStatus.update(this) { it.copy(library = it.library.copy(ready = false, code = "library_unsupported")) }
            return
        }
        if (libraryFailure) return
        try {
            requireCore(status != null, "library_invalid")
            var current = status!!
            requireCore(current.text("code", "").isEmpty(), current.text("code", "library_unavailable"))
            if (!current.getBoolean("androidMigrated")) {
                val uploaded = core().upload(legacyLibrary(context))
                try {
                    current = core().request("library.import_legacy", JSONObject().put("objectId", uploaded.id)
                        .put("expectedLibraryRevision", current.integer("revision"))).getJSONObject("payload")
                } finally {
                    runCatching { core().request("object.release", JSONObject().put("id", uploaded.id), timeoutMS = 1000) }
                }
                requireCore(current.getBoolean("androidMigrated"), "library_invalid")
            }
            if (userLibrary.revision != current.integer("revision") || !userLibrary.ready) {
                userLibrary = readLibraryPages({ core().request("library.page", it).getJSONObject("payload") }, true).copy(ready = true)
                CoreStatus.update(this) { it.copy(library = userLibrary) }
            }
        } catch (failure: Throwable) {
            val code = (failure as? CoreFailure)?.code ?: "library_invalid"
            libraryFailure = code != "library_conflict"
            userLibrary = userLibrary.copy(ready = false, code = code)
            CoreStatus.update(this) { it.copy(library = it.library.copy(ready = false, code = code)) }
        }
    }

    fun retryLibrary(): String = submit("library.retry") {
        requireCore(core().libraryCapable, "library_unsupported")
        libraryFailure = false
        userLibrary = userLibrary.copy(ready = false)
        val status = core().request("library.retry").getJSONObject("payload")
        refreshLibrarySafely(status)
        requireCore(userLibrary.ready, userLibrary.code.ifEmpty { "library_unavailable" })
    }

    fun mutateLibrary(mutation: LibraryMutation, expectedRevision: Long): String = submit("library.mutate") {
        requireCore(core().libraryCapable, "library_unsupported")
        requireCore(userLibrary.ready && userLibrary.migrated, "library_unavailable")
        try {
            core().request("library.mutate", JSONObject().put("expectedLibraryRevision", expectedRevision).put("mutation", mutation.payload()))
        } catch (failure: Throwable) {
            // Reread authority before reporting a conflict; never replay a stale
            // editor snapshot over an unrelated mutation.
            userLibrary = userLibrary.copy(ready = false)
            throw failure
        }
    }

    private fun submit(operation: String = "command", pointID: String = "", onFailure: (String) -> Unit = {}, id: String = newID(), action: () -> Unit): String {
        fun result(state: String, code: String = "") {
            val generation = points.firstOrNull { it.id == pointID }?.generation ?: 0
            CoreStatus.update(this) { it.copy(operations = (it.operations.filterNot { value -> value.id == id } + CommandResult(id, operation, pointID, state, code, generation)).takeLast(32)) }
        }
        if (!accepting.get()) {
            diagnostic(operation, "core_stopped")
            result("failed", "core_stopped")
            onFailure("core_stopped")
            return id
        }
        if (scheduledCommands.incrementAndGet() > 8) {
            scheduledCommands.decrementAndGet()
            diagnostic(operation, "busy")
            result("failed", "busy")
            onFailure("busy")
            CoreStatus.update(this) { it.copy(lastResult = "操作较多，请稍后重试") }
            return id
        }
        result("pending")
        CoreStatus.update(this) { it.copy(busy = true, lastResult = "") }
        lifetime.launch {
            try {
                // A snapshot may own the mutex when the UI requests a captcha.
                // Wait for it; tryLock silently discarded those user commands.
                commands.withLock {
                    requireCore(accepting.get() && !closed.get(), "core_stopped")
                    try {
                        action()
                        CoreStatus.update(this@CoreController) { it.copy(lastResult = "操作已提交；以会话状态为准") }
                        refreshSnapshot()
                        diagnostic(operation, "accepted")
                        result("accepted")
                    } catch (failure: CancellationException) {
                        throw failure
                    } catch (failure: Throwable) {
                        val code = (failure as? CoreFailure)?.code ?: "operation_failed"
                        diagnostic(operation, code)
                        onFailure(code)
                        result("failed", code)
                        CoreStatus.update(this@CoreController) { it.copy(lastResult = "操作失败：$code") }
                        // Re-read authority after a possibly persisted write.
                        runCatching { refreshConfig(); refreshSnapshot() }
                    }
                }
            } catch (_: CancellationException) {
                diagnostic(operation, "core_stopped")
                result("failed", "core_stopped")
            } catch (failure: Throwable) {
                val code = (failure as? CoreFailure)?.code ?: "operation_failed"
                diagnostic(operation, code)
                onFailure(code)
                result("failed", code)
            } finally {
                val busy = scheduledCommands.decrementAndGet() > 0
                CoreStatus.update(this@CoreController) { it.copy(busy = busy) }
            }
        }
        return id
    }

    fun updateConfig(text: String) = submit("config.update") { commitConfiguration(text) }

    fun inspectGateway(address: String, protocol: String, kind: String): String {
        val inspectionID = newID()
        return submit("gateway.inspect", id = inspectionID) {
            val response = core().request("gateway.inspect", JSONObject().put("address", address).put("protocol", protocol).put("kind", kind), timeoutMS = 18000).getJSONObject("payload")
            val certificate = response.optJSONObject("certificate")
            val methods = response.optJSONArray("methods") ?: JSONArray()
            requireCore(methods.length() <= 32, "invalid_message")
            val result = GatewayInspection(inspectionID, address, kind, (0 until methods.length()).map { index ->
                methods.getJSONObject(index).let { GatewayMethod(it.text("type"), it.text("domain"), it.text("name")) }
            }, certificate?.text("sha256").orEmpty(), certificate?.text("subject").orEmpty(), certificate?.text("issuer").orEmpty(),
                certificate?.integer("notBefore") ?: 0, certificate?.integer("notAfter") ?: 0)
            CoreStatus.update(this) { it.copy(inspection = result) }
        }
    }

    fun probeService(id: String, appID: String): String {
        val operationID = newID()
        return submit("service.probe", id, id = operationID) {
            val point = points.firstOrNull { it.id == id } ?: throw CoreFailure("not_found")
            val response = staleRetry {
                core().request("service.probe", JSONObject().put("applicationId", appID),
                    CoreScope(pointID = id, generation = point.generation, revision = revision, resourceVersion = point.resourceVersion), timeoutMS = 6000).getJSONObject("payload")
            }
            val targets = response.getJSONArray("targets")
            requireCore(response.text("applicationId") == appID && targets.length() <= 4, "invalid_message")
            val result = ServiceProbeStatus(id, point.generation, point.resourceVersion, appID, (0 until targets.length()).map { index ->
                targets.getJSONObject(index).let { ServiceProbeTarget(it.text("address"), it.getBoolean("connected"), it.integer("milliseconds")) }
            }, operationID, revision)
            CoreStatus.update(this) { it.copy(serviceProbe = result) }
        }
    }

    private fun commitConfiguration(text: String) {
        val data = text.toByteArray(Charsets.UTF_8)
        requireCore(data.size <= MAX_OBJECT, "config_too_large")
        val config = parseJSON(data, MAX_OBJECT) as JSONObject
        // Core remains the config validator. Do not accept secret-bearing
        // fields here, or expose desktop-only imports as a mobile shortcut.
        requireCore(!config.has("password") && !config.has("totp"), "invalid_request")
        val objectID = core().upload(data)
        try {
            core().request("config.update", JSONObject().put("objectId", objectID.id).put("expectedRevision", revision), CoreScope(revision = revision))
        } finally {
            runCatching { core().request("object.release", JSONObject().put("id", objectID.id), timeoutMS = 1000) }
        }
        refreshConfig()
    }

    fun savePoint(text: String, address: String = "", credentials: CredentialUpdate? = null) = submit("point.save") {
        val point = parseJSON(text.toByteArray(Charsets.UTF_8), 65536) as JSONObject
        requireCore(validID(point.text("id")), "invalid_request")
        if (address.isNotEmpty()) {
            val parsed = core().request("access.parse", JSONObject().put("address", address)).getJSONObject("payload")
            point.put("server", parsed.text("server")).put("port", parsed.integer("port"))
        }
        val next = JSONObject(configuration.toString())
        val list = next.getJSONArray("points")
        val index = (0 until list.length()).firstOrNull { list.getJSONObject(it).text("id") == point.text("id") }
        if (index == null) list.put(point) else list.put(index, point)
        commitConfiguration(next.toString())
        // Config validation establishes the canonical secret scope first.
        // A secret write failure leaves the editor open for retry.
        if (credentials != null) host.updateCredentials(point.text("id"), credentials)
    }

    fun deletePoint(id: String) = submit("point.delete", id) {
        val next = JSONObject(configuration.toString())
        val list = next.getJSONArray("points")
        val index = (0 until list.length()).firstOrNull { list.getJSONObject(it).text("id") == id } ?: throw CoreFailure("not_found")
        list.remove(index)
        commitConfiguration(next.toString())
    }

    fun resources(id: String, offset: Int, applicationsOnly: Boolean = false) = submit("resources.page", id) {
        val point = points.firstOrNull { it.id == id } ?: throw CoreFailure("not_found")
        fun requestPage(): JSONObject {
            val scope = CoreScope(pointID = id, generation = point.generation, revision = revision, resourceVersion = point.resourceVersion)
            val payload = core().request("resources.page", JSONObject().put("offset", offset).put("limit", 32)
                .put("kind", if (applicationsOnly) "applications" else ""), scope).getJSONObject("payload")
            return parseJSON(core().readObject(ObjectDescriptor.from(payload.getJSONObject("object")), scope), MAX_OBJECT) as JSONObject
        }
        val value = staleRetry { requestPage() }
        requireCore(value.text("pointId") == id && value.integer("gatewayGeneration") == point.generation && value.text("resourceVersion") == point.resourceVersion, "stale")
        val entries = value.getJSONArray("entries")
        requireCore(entries.length() <= 32)
        val rows = (0 until entries.length()).map { index ->
            val entry = entries.getJSONObject(index)
            when (entry.text("kind")) {
                "ip" -> entry.getJSONObject("ip").let { ResourceRow("IP ${it.text("min")}–${it.text("max")} · ${it.text("protocol")} ${it.integer("portMin")}–${it.integer("portMax")}") }
                "domain" -> entry.getJSONObject("domain").let { ResourceRow("域名 ${it.text("domain")} · ${it.text("protocol")} ${it.integer("portMin")}–${it.integer("portMax")}") }
                "dns" -> entry.getJSONObject("dns").let { ResourceRow("DNS ${it.text("name")} → ${it.getJSONArray("addresses")}") }
                "suffix" -> ResourceRow("内部后缀 ${entry.text("suffix")}")
                "application" -> entry.getJSONObject("application").let {
                    val addresses = it.optJSONArray("addresses") ?: JSONArray()
                    requireCore(addresses.length() <= 16, "invalid_message")
                    ResourceRow(it.text("name"), it.text("id"), it.getBoolean("disabled"), it.text("type", ""), it.text("description", ""),
                        it.text("url", ""), (0 until addresses.length()).map(addresses::getString),
                        it.integer("addressCount", addresses.length().toLong()).toInt(), it.optBoolean("metadataTruncated"))
                }
                else -> throw CoreFailure("invalid_message")
            }
        }
        CoreStatus.update(this) { current ->
            val old = current.servicePages[id]
            val combined = if (applicationsOnly && offset > 0) {
                requireCore(old != null && old.revision == revision && old.generation == point.generation && old.version == point.resourceVersion && old.next == offset, "stale")
                old!!.rows + rows
            } else rows
            val next = value.integer("nextOffset").toInt()
            val total = value.integer("total").toInt()
            requireCore(total >= offset + rows.size && (next == -1 && offset + rows.size == total || next == offset + rows.size && next > offset && next < total), "invalid_message")
            val page = ResourcePage(id, point.generation, point.resourceVersion, combined, next, total, revision)
            requireCore(!applicationsOnly || combined.size <= 4096 && current.servicePages.filterKeys { it != id }.values.sumOf { it.rows.size } + combined.size <= 16384, "resources_too_large")
            if (applicationsOnly) {
                fun characters(rows: List<ResourceRow>): Long = rows.sumOf { row ->
                    row.label.length.toLong() + row.applicationID.length + row.type.length + row.description.length + row.url.length + row.addresses.sumOf { it.length }
                }
                requireCore(characters(combined) + current.servicePages.filterKeys { it != id }.values.sumOf { characters(it.rows) } <= 4L * 1024 * 1024, "resources_too_large")
            }
            if (applicationsOnly) current.copy(servicePages = current.servicePages + (id to page)) else current.copy(resources = page)
        }
    }

    fun disableApplication(id: String, appID: String, disabled: Boolean) = submit("application.toggle", id) {
        requireCore(appID.isNotEmpty() && appID.length <= 1024, "invalid_request")
        val next = JSONObject(configuration.toString())
        val list = next.getJSONArray("points")
        val point = (0 until list.length()).map { list.getJSONObject(it) }.firstOrNull { it.text("id") == id } ?: throw CoreFailure("not_found")
        val old = point.optJSONArray("disabledApps") ?: JSONArray()
        val values = (0 until old.length()).map { old.getString(it) }.toMutableSet()
        if (disabled) values.add(appID) else values.remove(appID)
        point.put("disabledApps", JSONArray(values.sorted()))
        commitConfiguration(next.toString())
    }

    fun preview(network: String, address: String) = submit("route.preview") {
        val value = staleRetry {
            core().request("route.preview", JSONObject().put("network", network).put("address", address), CoreScope(revision = revision)).getJSONObject("payload")
        }
        val owners = value.getJSONArray("owners")
        CoreStatus.update(this) { it.copy(preview = "${value.text("action")} · ${value.text("target")}\n${value.text("reason")}\n归属：$owners\n这是策略预览；实际接管还取决于路由、历史保护与已确认映射。") }
    }

    fun point(operation: String, id: String, password: String = "", totp: String = "", saveCredentials: Boolean = false, saveSessions: Boolean = false,
              confirmCapture: Boolean = false) = submit("point.$operation", id) {
        val point = points.firstOrNull { it.id == id } ?: throw CoreFailure("not_found")
        requireCore(operation in setOf("connect", "disconnect", "logout"))
        if (operation == "connect") {
            requireCore(points.none { it.id == id && it.state in setOf("connecting", "authenticating", "reconnecting") }, "busy")
            host.policy(id, saveCredentials, saveSessions)
            // Empty inputs reuse memory or explicitly saved values.
            if (password.isNotEmpty()) host.setSecret(id, "password", password)
            if (totp.isNotEmpty()) host.setSecret(id, "totp", totp)
            if (confirmCapture && recovery.applications == null) recovery.capture(ApplicationSelection())
        }
        val scope = configuredScopes().firstOrNull { it.pointID == id } ?: throw CoreFailure("scope_mismatch")
        if (operation != "connect") recovery.point(scope, false)
        core().request("point.$operation", scope = CoreScope(pointID = id, generation = point.generation, revision = revision))
        if (operation == "connect") recovery.point(scope, true)
        if (operation == "logout") {
            host.forget(id)
        }
    }

    // importRelay parses one pasted v1 share code in the core, upserts the
    // lan_relay node by share identity and stores the bearer token in the device
    // vault. The token never enters a snapshot, a log line or the editor state.
    fun importRelay(code: String) = submit("relay.import") {
        requireCore(process?.relayCapable == true, "unsupported")
        requireCore(code.length in 1..8192, "invalid_request")
        val response = core().request("relay.parse", JSONObject().put("code", code.trim()), timeoutMS = 8000)
            .getJSONObject("payload")
        val imported = parseRelayImport(response)
        requireCore(imported.version == 1, "invalid_message")
        saveRelayNode(imported)
    }

    // relayCheck parses a pasted code and tells the page whether the share is
    // already a node, without touching the configuration or the credential.
    fun relayCheck(code: String) {
        if (!accepting.get() || closed.get() || code.length !in 1..8192) return
        lifetime.launch {
            try {
                commands.withLock {
                    if (!accepting.get() || closed.get()) return@withLock
                    val imported = parseRelayImport(core().request("relay.parse", JSONObject().put("code", code.trim()), timeoutMS = 8000)
                        .getJSONObject("payload"))
                    val points = configuration.optJSONArray("points") ?: JSONArray()
                    val existingID = relayPointID(points, imported.shareID)
                    val existing = existingID?.let { target ->
                        (0 until points.length()).map { points.getJSONObject(it) }.firstOrNull { it.text("id") == target }
                    }
                    val version = existing?.optJSONObject("relay")?.optInt("version", 1) ?: 0
                    val preview = RelayImportPreview(imported.server, imported.port, imported.shareID, imported.fingerprint,
                        imported.name, imported.version, existingID != null, if (existingID != null) version else 0)
                    CoreStatus.update(this@CoreController) { current -> current.copy(relayPreview = preview) }
                }
            } catch (_: CancellationException) {
            } catch (failure: Throwable) {
                val code = (failure as? CoreFailure)?.code ?: "invalid_code"
                if (code !in setOf("stale", "core_stopped", "core_closed", "canceled")) {
                    CoreStatus.update(this@CoreController) { it.copy(relayPreview = null) }
                    diagnostic("relay.parse", code)
                }
            }
        }
    }

    fun relayClearPreview() { CoreStatus.update(this) { it.copy(relayPreview = null) } }

    // saveRelayNode upserts the node by share identity, then stores the
    // credential. Configuration validation establishes the scope first; a
    // refused secret write fails the import instead of leaving a token-less node.
    private fun saveRelayNode(imported: RelayImported) {
        val next = JSONObject(configuration.toString())
        val points = next.optJSONArray("points") ?: JSONArray().also { next.put("points", it) }
        val existingID = relayPointID(points, imported.shareID)
        val id = existingID ?: newID()
        val existing = existingID?.let { target ->
            (0 until points.length()).map { points.getJSONObject(it) }.firstOrNull { it.text("id") == target }
        }
        // A pasted v1 code must never replace a paired device credential: a
        // device key is revocable per device, a share token is not. Upgrading
        // v1 to v2 is fine; downgrading is refused and explained.
        if (relayImportDowngrades(imported.version, existing)) throw CoreFailure("already_paired")
        val point = relayPoint(imported, id, existing)
        val index = (0 until points.length()).firstOrNull { points.getJSONObject(it).text("id") == id }
        if (index == null) points.put(point) else points.put(index, point)
        commitConfiguration(next.toString())
        host.updateCredentials(id, CredentialUpdate(imported.token, "", saveCredentials = true, saveSessions = false))
        CoreStatus.update(this) { it.copy(relayImportedPointID = id) }
    }

    // relayBrowseStart/Stop own the receiver's discovery session. They stay
    // quiet: opening a page is not an operation the user has to read about.
    fun relayBrowseStart() = relayQuiet("relay.browse.start")
    fun relayBrowseStop() = relayQuiet("relay.browse.stop")
    fun relayPairCancel() = relayQuiet("relay.pair.cancel")

    private fun relayQuiet(operation: String) {
        if (!accepting.get() || closed.get()) return
        lifetime.launch {
            try {
                commands.withLock {
                    if (!accepting.get() || closed.get()) return@withLock
                    applyRelayStatus(core().request(operation, JSONObject(), timeoutMS = 8000).getJSONObject("payload"))
                }
            } catch (_: CancellationException) {
            } catch (failure: Throwable) {
                val code = (failure as? CoreFailure)?.code ?: "operation_failed"
                if (code !in setOf("stale", "core_stopped", "core_closed", "canceled")) diagnostic(operation, code)
            }
        }
    }

    fun relayPairStart(host: String, port: Int, shareID: String, name: String, pin: String, device: String) = submit("relay.pair.start") {
        requireCore(process?.relayCapable == true, "unsupported")
        requireCore(host.length in 7..15 && port in 1..65535 && shareID.matches(Regex("[A-Za-z0-9_-]{22}")) &&
            name.toByteArray(Charsets.UTF_8).size <= 160 && device.length <= 64 && pin.matches(Regex("[0-9]{8}")), "invalid_request")
        applyRelayStatus(core().request("relay.pair.start", JSONObject().put("host", host).put("port", port)
            .put("shareId", shareID).put("name", name).put("device", device).put("pin", pin)).getJSONObject("payload"))
    }

    fun relayPairFinish() = submit("relay.pair.finish") {
        requireCore(process?.relayCapable == true, "unsupported")
        val imported = parseRelayImport(core().request("relay.pair.finish", JSONObject()).getJSONObject("payload"))
        requireCore(imported.version == 2, "invalid_message")
        // Store the credential before acknowledging: a refused save leaves the
        // approved attempt in place so the user can retry instead of losing a
        // grant the host already issued.
        saveRelayNode(imported)
        core().request("relay.pair.ack", JSONObject())
        CoreStatus.update(this) { it.copy(relay = it.relay.copy(pair = RelayPairState())) }
    }

    private fun applyRelayStatus(payload: JSONObject) {
        val relay = parseRelayState(payload)
        CoreStatus.update(this) { it.copy(relay = relay, relaySupported = relay.supported || it.relaySupported) }
        syncMulticast(CoreStatus.state.value.share, relay.discovery.browsing)
    }

    // staleRetry re-runs one read command after refreshing the configuration.
    // A configuration write (a share operation, an editor save) moves the
    // revision; the core refuses an old one until the service has applied it, and
    // surfacing that race as a permanent red error is wrong.
    private fun <T> staleRetry(block: () -> T): T = try {
        block()
    } catch (failure: Throwable) {
        if ((failure as? CoreFailure)?.code != "stale") throw failure
        refreshConfig()
        block()
    }

    private fun AuthenticationStatus.scope() = CoreScope(pointID, attemptID, generation)

    fun details(pending: AuthenticationStatus) {
        CoreStatus.update(this) { it.copy(authenticationLoadingID = pending.id, authenticationFailureID = "", authenticationFailure = "") }
        submit("auth.get", onFailure = { code ->
            CoreStatus.update(this) { it.copy(authenticationLoadingID = "", authenticationFailureID = pending.id, authenticationFailure = code) }
        }) {
            val response = core().request("auth.get", JSONObject().put("id", pending.id), pending.scope()).getJSONObject("payload")
            val details = response.getJSONObject("details")
            requireCore(details.text("id") == pending.id, "stale")
            val image = response.optJSONObject("image")?.let {
                val objectID = ObjectDescriptor.from(it)
                requireCore(objectID.bytes <= 512 * 1024)
                core().readObject(objectID, pending.scope())
            }
            CoreStatus.update(this) { it.copy(details = AuthenticationDetails(pending, details.text("tip", ""), details.text("url", ""), image),
                authenticationLoadingID = "", authenticationFailureID = "", authenticationFailure = "") }
        }
    }

    fun answer(pending: AuthenticationStatus, value: String, canceled: Boolean) = submit(if (canceled) "auth.cancel" else "auth.answer", onFailure = { code ->
        CoreStatus.update(this) { it.copy(authenticationFailureID = pending.id, authenticationFailure = code) }
    }) {
        requireCore(value.toByteArray(Charsets.UTF_8).size <= 16384, "answer_too_large")
        core().request(if (canceled) "auth.cancel" else "auth.answer", JSONObject().put("id", pending.id).put("value", value), pending.scope())
        dismissDetails()
    }

    fun dismissDetails() { CoreStatus.update(this) { it.copy(details = null) } }

    fun recovery(enabled: Boolean) = submit("recovery.intent") {
        recovery.enable(enabled)
        CoreStatus.update(this) { it.copy(recoveryEnabled = enabled) }
    }

    fun capture(mode: String, packages: List<String>) = submit("vpn.capture") {
        val applications = ApplicationSelection(mode, packages).validate(context.packageName)
        recovery.capture(applications)
        captureFailedAt = ""
        CoreStatus.update(this) { it.copy(captureFailure = "") }
        try { captureInternal(applications) } catch (failure: Throwable) {
            captureFailedAt = signature()
            CoreStatus.update(this) { it.copy(captureFailure = (failure as? CoreFailure)?.code ?: "capture_failed") }
            throw failure
        }
    }

    private fun captureInternal(applications: ApplicationSelection) {
        val policy = network ?: throw CoreFailure("network_unavailable")
        val prepare = guards.prepare(policy.addresses, applications)
        val objectID = captureStep("vpn.upload") { core().upload(prepare.toString().toByteArray(Charsets.UTF_8)) }
        val response = try {
            captureStep("vpn.prepare") {
                core().request("vpn.prepare", JSONObject().put("objectId", objectID.id),
                    CoreScope(revision = revision, networkEpoch = policy.epoch)).getJSONObject("payload")
            }
        } finally {
            runCatching { core().request("object.release", JSONObject().put("id", objectID.id), timeoutMS = 1000) }
        }
        val raw = parseJSON(core().readObject(ObjectDescriptor.from(response.getJSONObject("object"))), MAX_OBJECT) as JSONObject
        val plan = captureStep("vpn.plan") { TunPlan.from(raw) }
        var established = false
        try {
            requireCore(plan.revision == revision && plan.networkEpoch == policy.epoch, "stale")
            requireCore(plan.applications == applications, "stale")
            captureStep("vpn.guard") { guards.record(plan) }
            val file = captureStep("vpn.establish") { establish(plan) }
            established = true
            captureStep("vpn.attach") { core().attach(plan, file) }
            captureSignature = signature()
            captureFailedAt = ""
            CoreStatus.update(this) { it.copy(appliedApplicationMode = applications.mode, appliedPackages = applications.packages, captureFailure = "") }
        } catch (failure: Throwable) {
            runCatching {
                core().request("vpn.abort", JSONObject().put("planId", plan.id).put("established", established), timeoutMS = 2000)
            }
            throw failure
        }
    }

    private fun <T> captureStep(operation: String, action: () -> T): T = try { action() } catch (failure: Throwable) {
        val code = (failure as? CoreFailure)?.code ?: "operation_failed"
        // "stale" is a self-healing race with a configuration write; recording it
        // would make every successful retry look like a failure in diagnostics.
        if (code != "stale") diagnostic(operation, code)
        throw failure
    }

    private fun shareSupported(): Boolean = process?.shareCapable == true

    // 备份同步：同步与预览在 core 里后台跑（网络可能超过一次请求的预算），
    // 这里只负责提交请求并刷新一次状态，进展靠 state_poll 带回来。
    // 手机上的密钥策略是 host 持有、按次下发：密码只随请求走，不落到 core 里。
    fun backupConfigure(endpoint: String, user: String, password: String, dir: String) = submit("backup.configure") {
        val payload = core().request("backup.configure", JSONObject().put("endpoint", endpoint)
            .put("user", user).put("password", password).put("dir", dir), timeoutMS = 25000)
            .getJSONObject("payload")
        applyBackupReply(payload)
    }

    fun backupLocal(passphrase: String) = submit("backup.local") {
        requireCore(passphrase.isNotBlank(), "backup_passphrase_required")
        val payload = core().request("backup.local", JSONObject().put("passphrase", passphrase), timeoutMS = 60000)
            .getJSONObject("payload")
        applyBackupReply(payload)
    }

    fun backupSync(passphrase: String, password: String, force: Boolean) = submit("backup.sync") {
        requireCore(passphrase.isNotBlank(), "backup_passphrase_required")
        val payload = core().request("backup.sync",
            JSONObject().put("passphrase", passphrase).put("password", password).put("force", force),
            timeoutMS = 15000)
            .getJSONObject("payload")
        applyBackupReply(payload)
    }

    fun backupPreview(passphrase: String, password: String, snapshot: String) = submit("backup.preview") {
        requireCore(passphrase.isNotBlank(), "backup_passphrase_required")
        val payload = core().request("backup.preview", JSONObject().put("passphrase", passphrase)
            .put("password", password).put("snapshot", snapshot), timeoutMS = 15000)
            .getJSONObject("payload")
        applyBackupReply(payload)
    }

    fun backupApply(passphrase: String) = submit("backup.apply") {
        requireCore(passphrase.isNotBlank(), "backup_passphrase_required")
        val payload = core().request("backup.apply", JSONObject().put("passphrase", passphrase), timeoutMS = 60000)
            .getJSONObject("payload")
        applyBackupReply(payload)
    }

    fun backupCancel() = submit("backup.cancel") {
        applyBackupReply(core().request("backup.cancel").getJSONObject("payload"))
    }

    private fun applyBackupReply(payload: JSONObject) {
        val next = parseBackupSnapshot(payload.optJSONObject("backup")) ?: return
        CoreStatus.update(this) { it.copy(backup = next) }
    }

    fun shareEnable(pointID: String, interfaceName: String, ipv4: String, port: Int, discovery: Boolean, name: String) = submit("share.enable") {
        requireCore(shareSupported(), "share_unavailable")
        requireCore(validID(pointID) && interfaceName.length <= 32 && ipv4.length <= 45 && port in 0..65535 && name.length <= 256, "invalid_request")
        val response = core().request("share.enable", JSONObject().put("pointId", pointID).put("interfaceName", interfaceName)
            .put("preferredIpv4", ipv4).put("port", port).put("discovery", discovery).put("discoveryName", name)).getJSONObject("payload")
        applyShareReply(response)
    }

    fun sharePause() = submit("share.pause") {
        requireCore(shareSupported(), "share_unavailable")
        applyShareReply(core().request("share.pause", JSONObject()).getJSONObject("payload"))
    }

    fun shareResume() = submit("share.resume") {
        requireCore(shareSupported(), "share_unavailable")
        applyShareReply(core().request("share.resume", JSONObject()).getJSONObject("payload"))
    }

    fun shareDisable() = submit("share.disable") {
        requireCore(shareSupported(), "share_unavailable")
        applyShareReply(core().request("share.disable", JSONObject()).getJSONObject("payload"))
        CoreStatus.update(this) { it.copy(shareCode = "", sharePair = null) }
    }

    fun shareCode() = submit("share.code") {
        requireCore(shareSupported(), "share_unavailable")
        val response = core().request("share.code", JSONObject()).getJSONObject("payload")
        val code = response.text("code")
        // The code is a bearer credential: bounded, never written anywhere.
        requireCore(code.isNotEmpty() && code.length <= 2048, "invalid_message")
        applyShareReply(response)
        CoreStatus.update(this) { it.copy(shareCode = code) }
    }

    fun shareRetry() = submit("share.retry") {
        requireCore(shareSupported(), "share_unavailable")
        applyShareReply(core().request("share.retry", JSONObject()).getJSONObject("payload"))
    }

    fun shareDiscovery(enabled: Boolean, name: String) = submit("share.discovery.update", onFailure = { code ->
        if (code == "discovery_persist") CoreStatus.update(this) {
            it.copy(lastResult = "发现已停止，但偏好保存失败；本次运行不会自动重新发布，可重试保存。")
        }
    }) {
        requireCore(shareSupported(), "share_unavailable")
        requireCore(name.length <= 256, "invalid_request")
        applyShareReply(core().request("share.discovery.update", JSONObject().put("enabled", enabled).put("name", name)).getJSONObject("payload"))
    }

    fun shareDiscoveryRetry() = submit("share.discovery.retry") {
        requireCore(shareSupported(), "share_unavailable")
        applyShareReply(core().request("share.discovery.retry", JSONObject()).getJSONObject("payload"))
    }

    fun sharePair(operation: String, id: String) = submit("share.pair") {
        requireCore(shareSupported(), "share_unavailable")
        requireCore(operation in setOf("list", "create", "cancel", "approve", "reject", "revoke", "revoke-all") && id.length <= 128, "invalid_request")
        val response = core().request("share.pair", JSONObject().put("operation", operation).put("id", id)).getJSONObject("payload")
        val pair = response.optJSONObject("pair")?.let { parseSharePair(it) }
        applyShareReply(response)
        CoreStatus.update(this) { current ->
            // Only a create response carries a PIN; every other answer merges so
            // a background list refresh cannot erase the code on screen.
            current.copy(sharePair = pair?.let { next ->
                if (operation == "create") next.copy(pin = next.pin) else mergePairPin(current.sharePair, next)
            })
        }
    }

    // sharePairList refreshes the pairing panel without consuming an operation
    // slot, marking the core busy or writing a "command accepted" line: it runs
    // every few seconds while the share page is open.
    fun sharePairList() {
        if (!accepting.get() || closed.get()) return
        lifetime.launch {
            try {
                commands.withLock {
                    if (!accepting.get() || closed.get()) return@withLock
                    val response = core().request("share.pair", JSONObject().put("operation", "list").put("id", ""))
                        .getJSONObject("payload")
                    val pair = response.optJSONObject("pair")?.let { parseSharePair(it) }
                    applyShareReply(response)
                    CoreStatus.update(this@CoreController) { current ->
                        current.copy(sharePair = pair?.let { mergePairPin(current.sharePair, it) })
                    }
                }
            } catch (_: CancellationException) {
            } catch (failure: Throwable) {
                val code = (failure as? CoreFailure)?.code ?: "pair_refresh_failed"
                if (code !in setOf("stale", "core_stopped", "core_closed", "canceled")) diagnostic("share.pair.list", code)
            }
        }
    }

    fun shareClearCode() { CoreStatus.update(this) { it.copy(shareCode = "") } }
    fun shareClearPair() { CoreStatus.update(this) { it.copy(sharePair = null) } }

    fun fail(code: String) {
        synchronized(resourceLock) {
            if (!accepting.compareAndSet(true, false)) return
            CoreStatus.update(this) { it.copy(ready = false, busy = false, detail = "应用核心已停止：$code；正在交由恢复协调器处理", details = null) }
        }
        process?.abort()
        shutdownLAN()
        failed(code)
    }

    fun abort() {
        accepting.set(false)
        process?.abort()
    }

    fun quiesce() { accepting.set(false); lifetime.cancel(); shutdownLAN() }

    private fun shutdownLAN() {
        lanJob?.cancel()
        lanJob = null
        synchronized(resourceLock) {
            lan?.close()
            lan = null
            multicast?.close()
            multicast = null
        }
    }

    override fun close() {
        if (!closed.compareAndSet(false, true)) return
        accepting.set(false)
        lifetime.cancel()
        shutdownLAN()
        val released = synchronized(resourceLock) { process.also { process = null } }
        runCatching { released?.close() }
        CoreStatus.detach(this)
    }
}
