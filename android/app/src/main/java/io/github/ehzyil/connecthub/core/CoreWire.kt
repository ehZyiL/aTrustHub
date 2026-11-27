package io.github.ehzyil.connecthub.core

import android.util.JsonReader
import android.util.JsonToken
import org.json.JSONArray
import org.json.JSONObject
import java.io.ByteArrayOutputStream
import java.io.InputStream
import java.io.StringReader
import java.math.BigDecimal
import java.nio.ByteBuffer
import java.nio.charset.CodingErrorAction
import java.security.MessageDigest
import java.util.UUID

internal const val MAX_MESSAGE = 64 * 1024
internal const val MAX_CHUNK = 32 * 1024
internal const val MAX_OBJECT = 2 * 1024 * 1024
internal const val MAX_QUEUE_BYTES = 256 * 1024

// Exceptions carry stable codes only. Never retain a payload or upstream text.
class CoreFailure(val code: String) : Exception(code)
internal fun requireCore(condition: Boolean, code: String = "invalid_message") {
    if (!condition) throw CoreFailure(code)
}

internal fun newID(): String = UUID.randomUUID().toString()
internal fun validID(value: String) = value.length in 1..128 && value.all {
    it in 'a'..'z' || it in 'A'..'Z' || it in '0'..'9' || it == '-' || it == '_'
}
internal fun sha256(data: ByteArray): String = MessageDigest.getInstance("SHA-256")
    .digest(data).joinToString("") { "%02x".format(it.toInt() and 255) }

internal fun readBoundedBytes(input: InputStream, maximum: Int): ByteArray {
    val output = ByteArrayOutputStream()
    val buffer = ByteArray(4096)
    while (true) {
        val count = input.read(buffer)
        if (count < 0) return output.toByteArray()
        requireCore(output.size() + count <= maximum, "storage_corrupt")
        output.write(buffer, 0, count)
    }
}

internal fun JSONObject.fields(allowed: Set<String>) {
    requireCore(keys().asSequence().all { it in allowed })
}
internal fun JSONObject.text(key: String, default: String? = null): String {
    if (!has(key) && default != null) return default
    val value = opt(key)
    requireCore(value is String)
    return value as String
}
internal fun JSONObject.integer(key: String, default: Long? = null): Long {
    if (!has(key) && default != null) return default
    val value = opt(key)
    requireCore(value is Number)
    return try {
        BigDecimal((value as Number).toString()).longValueExact()
    } catch (_: ArithmeticException) {
        throw CoreFailure("invalid_message")
    }
}

// Android's JSONObject parser accepts non-JSON syntax. JsonReader supplies a
// strict grammar, duplicate-key rejection and bounded recursion before use.
internal fun parseJSON(data: ByteArray, limit: Int = MAX_MESSAGE): Any {
    requireCore(data.isNotEmpty() && data.size <= limit)
    val decoder = Charsets.UTF_8.newDecoder().onMalformedInput(CodingErrorAction.REPORT)
        .onUnmappableCharacter(CodingErrorAction.REPORT)
    val text = decoder.decode(ByteBuffer.wrap(data)).toString()
    JsonReader(StringReader(text)).use { reader ->
        reader.isLenient = false
        fun value(depth: Int): Any {
            requireCore(depth <= 64)
            return when (reader.peek()) {
                JsonToken.BEGIN_OBJECT -> {
                    val result = JSONObject()
                    reader.beginObject()
                    while (reader.hasNext()) {
                        val key = reader.nextName()
                        requireCore(!result.has(key))
                        result.put(key, value(depth + 1))
                    }
                    reader.endObject()
                    result
                }
                JsonToken.BEGIN_ARRAY -> {
                    val result = JSONArray()
                    reader.beginArray()
                    while (reader.hasNext()) result.put(value(depth + 1))
                    reader.endArray()
                    result
                }
                JsonToken.STRING -> reader.nextString()
                JsonToken.NUMBER -> BigDecimal(reader.nextString())
                JsonToken.BOOLEAN -> reader.nextBoolean()
                JsonToken.NULL -> { reader.nextNull(); JSONObject.NULL }
                else -> throw CoreFailure("invalid_message")
            }
        }
        val result = value(0)
        requireCore(reader.peek() == JsonToken.END_DOCUMENT)
        return result
    }
}

internal fun readFrame(input: InputStream): Pair<JSONObject, Int> {
    val bytes = ByteArrayOutputStream()
    while (true) {
        val next = input.read()
        requireCore(next >= 0, "core_eof")
        if (next == 10) {
            val result = parseJSON(bytes.toByteArray())
            requireCore(result is JSONObject)
            return (result as JSONObject) to (bytes.size() + 1)
        }
        requireCore(bytes.size() < MAX_MESSAGE - 1, "message_too_large")
        bytes.write(next)
    }
}

internal data class CoreScope(
    val pointID: String = "",
    val attemptID: String = "",
    val generation: Long = 0,
    val revision: Long = 0,
    val resourceVersion: String = "",
    val networkEpoch: Long = 0,
    val tunEpoch: Long = 0,
) {
    fun sameReply(other: CoreScope) = pointID == other.pointID &&
        attemptID == other.attemptID && generation == other.generation

    fun write(message: JSONObject) {
        if (pointID.isNotEmpty()) message.put("pointId", pointID)
        if (attemptID.isNotEmpty()) message.put("attemptId", attemptID)
        if (generation != 0L) message.put("gatewayGeneration", generation)
        if (revision != 0L) message.put("configRevision", revision)
        if (resourceVersion.isNotEmpty()) message.put("resourceVersion", resourceVersion)
        if (networkEpoch != 0L) message.put("networkEpoch", networkEpoch)
        if (tunEpoch != 0L) message.put("tunEpoch", tunEpoch)
    }
}

internal data class CoreMessage(val json: JSONObject, val bytes: Int) {
    val type = json.text("type")
    val operation = json.text("operation")
    val requestID = json.text("requestId", "")
    val scope = CoreScope(json.text("pointId", ""), json.text("attemptId", ""),
        json.integer("gatewayGeneration", 0), json.integer("configRevision", 0), json.text("resourceVersion", ""))
    val timeoutMS = json.integer("timeoutMs", 0)

    init {
        json.fields(setOf("protocolVersion", "instanceId", "runId", "requestId", "type", "operation", "sequence",
            "timeoutMs", "pointId", "attemptId", "gatewayGeneration", "resourceVersion", "configRevision", "networkEpoch", "tunEpoch", "payload", "error"))
        requireCore(json.integer("protocolVersion") == 1L, "incompatible")
        requireCore(validID(json.text("instanceId")) && validID(json.text("runId")))
        requireCore(json.integer("sequence") > 0 && timeoutMS in 0..300000)
        requireCore(operation.length in 1..64 && operation.all { it in 'a'..'z' || it == '.' || it == '_' })
        requireCore(type in setOf("hello", "request", "response", "event"))
        requireCore(if (type == "request" || type == "response") validID(requestID) else requestID.isEmpty())
        requireCore((scope.pointID.isEmpty() || validID(scope.pointID)) && (scope.attemptID.isEmpty() || validID(scope.attemptID)))
        requireCore(scope.generation >= 0 && scope.revision >= 0 && scope.resourceVersion.length <= 128)
        requireCore(json.integer("networkEpoch", 0) >= 0 && json.integer("tunEpoch", 0) >= 0)
        if (json.has("error") && !json.isNull("error")) {
            requireCore(type == "response")
            val fault = json.getJSONObject("error")
            fault.fields(setOf("code", "cause", "retryable", "scope", "detail"))
            requireCore(validID(fault.text("code")) && fault.opt("retryable") is Boolean)
            requireCore(fault.text("cause", "").length <= 128 && fault.text("scope", "").length <= 128 &&
                fault.text("detail", "").toByteArray(Charsets.UTF_8).size <= 4096)
        }
    }
}

internal data class ObjectDescriptor(val id: String, val bytes: Int, val chunks: Int, val digest: String) {
    fun json() = JSONObject().put("id", id).put("bytes", bytes).put("chunks", chunks).put("sha256", digest)

    companion object {
        fun from(json: JSONObject): ObjectDescriptor {
            json.fields(setOf("id", "bytes", "chunks", "sha256"))
            val bytes = json.integer("bytes")
            val chunks = json.integer("chunks")
            val digest = json.text("sha256")
            requireCore(validID(json.text("id")) && bytes in 1..MAX_OBJECT.toLong())
            requireCore(chunks == (bytes + MAX_CHUNK - 1) / MAX_CHUNK && chunks in 1..64)
            requireCore(digest.matches(Regex("[a-fA-F0-9]{64}")))
            return ObjectDescriptor(json.text("id"), bytes.toInt(), chunks.toInt(), digest.lowercase())
        }
        fun describe(data: ByteArray): ObjectDescriptor {
            requireCore(data.size in 1..MAX_OBJECT)
            return ObjectDescriptor(newID(), data.size, (data.size + MAX_CHUNK - 1) / MAX_CHUNK, sha256(data))
        }
    }
}
