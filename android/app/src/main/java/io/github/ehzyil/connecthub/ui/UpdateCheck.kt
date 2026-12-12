package io.github.ehzyil.connecthub.ui

import android.content.Context
import io.github.ehzyil.connecthub.BuildConfig
import org.json.JSONObject
import java.io.ByteArrayOutputStream
import java.io.IOException
import java.net.HttpURLConnection
import java.net.URL
import java.net.URLEncoder
import java.security.KeyFactory
import java.security.PublicKey
import java.security.Signature
import java.security.spec.X509EncodedKeySpec
import java.util.Base64

/**
 * 服务端清单里描述的一份可用更新。
 *
 * [url] 是安装包的直链（cf-auth 的 Worker 转发 R2），点「去下载」交给浏览器，
 * 安装由用户自己完成。Android 不做应用内安装：那需要 REQUEST_INSTALL_PACKAGES
 * 与「未知来源」授权，失败路径太多，收益也不大。
 */
data class AvailableUpdate(val version: String, val url: String, val notes: String, val size: Long)

/**
 * 更新提示的界面状态：启动时的静默检查与设置页的手动检查共用一份，
 * 免得两处各自记「有没有新版」。
 */
data class UpdateUiState(
    val checking: Boolean = false,
    val available: AvailableUpdate? = null,
    val message: String = "",
)

/**
 * 检查更新：拉签名清单、验签、和本机版本比较。
 *
 * 清单由 cf-auth 用许可私钥签 RS256（typ=connect-hub-update+jwt），公钥来自
 * 打包配置 `packaging/desktop-license/hub-license.json`，由 Gradle 写进 BuildConfig。
 * 验签不过就当作「没有更新」，绝不按版本号猜。
 */
object UpdateCheck {
    private const val PREFS = "connect-hub-update"
    private const val DISMISSED_KEY = "dismissed_version"
    private const val MANIFEST_LIMIT = 256 * 1024
    private const val PLATFORM = "android"
    private const val ARCH = "arm64"

    fun enabled(
        endpoint: String = BuildConfig.UPDATE_ENDPOINT,
        publicKey: String = BuildConfig.UPDATE_PUBLIC_KEY,
    ): Boolean = endpoint.isNotBlank() && publicKey.isNotBlank()

    /** 与桌面客户端 versionGreater 同一套规则：先比数字段，再比预发布后缀。 */
    fun isNewer(candidate: String, current: String): Boolean {
        val (aMain, aPre) = splitVersion(candidate)
        val (bMain, bPre) = splitVersion(current)
        val aParts = aMain.split(".")
        val bParts = bMain.split(".")
        for (index in 0 until maxOf(aParts.size, bParts.size)) {
            val left = leadingNumber(aParts.getOrNull(index))
            val right = leadingNumber(bParts.getOrNull(index))
            if (left != right) return left > right
        }
        if (aPre.isEmpty() && bPre.isNotEmpty()) return true
        if (aPre.isNotEmpty() && bPre.isEmpty()) return false
        return aPre > bPre
    }

    /** 只有「比本机新、且这个版本没被点过稍后」才提示。 */
    fun shouldPrompt(version: String, current: String, dismissed: String?): Boolean =
        isNewer(version, current) && version != dismissed

    fun manifestUrl(
        endpoint: String,
        product: String,
        channel: String,
        platform: String = PLATFORM,
        arch: String = ARCH,
    ): String {
        val query = listOf(
            "product" to product,
            "platform" to platform,
            "arch" to arch,
            "channel" to channel,
        ).joinToString("&") { (key, value) -> "$key=${URLEncoder.encode(value, "UTF-8")}" }
        return "$endpoint?$query"
    }

    /**
     * 校验 JWS 并返回载荷原文。header 必须是 RS256 + connect-hub-update+jwt，
     * 签名覆盖 "header.payload" 两个 base64 段。
     */
    fun verifyManifest(jws: String, publicKeyPem: String): String {
        val parts = jws.split(".")
        require(parts.size == 3) { "清单格式不正确" }
        val header = JSONObject(String(Base64.getUrlDecoder().decode(parts[0]), Charsets.UTF_8))
        require(header.optString("alg") == "RS256") { "清单签名算法不受支持" }
        require(header.optString("typ") == "connect-hub-update+jwt") { "清单类型不受支持" }
        val signed = (parts[0] + "." + parts[1]).toByteArray(Charsets.US_ASCII)
        val signature = Base64.getUrlDecoder().decode(parts[2])
        val verifier = Signature.getInstance("SHA256withRSA")
        verifier.initVerify(importPublicKey(publicKeyPem))
        verifier.update(signed)
        require(verifier.verify(signature)) { "清单签名校验失败" }
        return String(Base64.getUrlDecoder().decode(parts[1]), Charsets.UTF_8)
    }

    /** 把验过的载荷变成可用更新；平台/架构对不上或不是 https 直链都当作无效。 */
    fun parseManifest(payload: String, platform: String = PLATFORM, arch: String = ARCH): AvailableUpdate? {
        val json = JSONObject(payload)
        if (json.optString("platform") != platform || json.optString("arch") != arch) return null
        val version = json.optString("version").removePrefix("v").trim()
        if (version.isEmpty()) return null
        val url = json.optString("url")
        if (!url.startsWith("https://")) return null
        return AvailableUpdate(version, url, json.optString("notes"), json.optLong("size"))
    }

    /**
     * 一次完整的检查。[fetch] 只是为了让单元测试能塞假响应，生产走 [httpGet]。
     * 任何异常都返回 null：更新提示不应该影响应用正常启动。
     */
    fun check(
        current: String = BuildConfig.VERSION_NAME,
        endpoint: String = BuildConfig.UPDATE_ENDPOINT,
        product: String = BuildConfig.UPDATE_PRODUCT,
        channel: String = BuildConfig.UPDATE_CHANNEL,
        publicKey: String = BuildConfig.UPDATE_PUBLIC_KEY,
        platform: String = PLATFORM,
        arch: String = ARCH,
        fetch: (String) -> String = ::httpGet,
    ): AvailableUpdate? {
        if (!enabled(endpoint, publicKey)) return null
        // 网络失败、验签失败、字段不对，一律当作「没有更新」：提示条不该让应用启动变慢或报错。
        return runCatching {
            val envelope = JSONObject(fetch(manifestUrl(endpoint, product, channel, platform, arch)))
            val jws = envelope.optString("manifest")
            if (jws.isEmpty()) return@runCatching null
            val update = parseManifest(verifyManifest(jws, publicKey), platform, arch)
                ?: return@runCatching null
            update.takeIf { isNewer(it.version, current) }
        }.getOrNull()
    }

    fun dismissedVersion(context: Context): String? =
        context.getSharedPreferences(PREFS, Context.MODE_PRIVATE).getString(DISMISSED_KEY, null)

    fun dismiss(context: Context, version: String) {
        context.getSharedPreferences(PREFS, Context.MODE_PRIVATE).edit()
            .putString(DISMISSED_KEY, version).apply()
    }

    private fun httpGet(target: String): String {
        val connection = (URL(target).openConnection() as HttpURLConnection).apply {
            connectTimeout = 8_000
            readTimeout = 8_000
            requestMethod = "GET"
            setRequestProperty("Accept", "application/json")
        }
        try {
            if (connection.responseCode != HttpURLConnection.HTTP_OK) {
                throw IOException("清单接口返回 ${connection.responseCode}")
            }
            val buffer = ByteArrayOutputStream()
            connection.inputStream.use { input ->
                val chunk = ByteArray(16 * 1024)
                while (true) {
                    val read = input.read(chunk)
                    if (read <= 0) break
                    buffer.write(chunk, 0, read)
                    if (buffer.size() > MANIFEST_LIMIT) throw IOException("清单过大")
                }
            }
            return buffer.toString("UTF-8")
        } finally {
            connection.disconnect()
        }
    }

    private fun importPublicKey(pem: String): PublicKey {
        // 先去掉带空格的 PEM 头尾，再清掉换行：顺序反了会把 "BEGIN PUBLIC KEY"
        // 之间的空格也吃掉，armor 就匹配不上了。
        val body = pem
            .replace("-----BEGIN PUBLIC KEY-----", "")
            .replace("-----END PUBLIC KEY-----", "")
            .filterNot { it.isWhitespace() }
        val der = Base64.getDecoder().decode(body)
        return KeyFactory.getInstance("RSA").generatePublic(X509EncodedKeySpec(der))
    }

    private fun splitVersion(value: String): Pair<String, String> {
        val text = value.trim().removePrefix("v")
        val index = text.indexOfFirst { it == '-' || it == '+' }
        return if (index < 0) text to "" else text.substring(0, index) to text.substring(index + 1)
    }

    private fun leadingNumber(part: String?): Int =
        part?.takeWhile { it.isDigit() }?.toIntOrNull() ?: 0
}
