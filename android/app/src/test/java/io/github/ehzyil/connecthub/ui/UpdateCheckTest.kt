package io.github.ehzyil.connecthub.ui

import io.github.ehzyil.connecthub.BuildConfig
import org.json.JSONObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config
import java.security.KeyPair
import java.security.KeyPairGenerator
import java.security.PrivateKey
import java.security.PublicKey
import java.security.Signature
import java.util.Base64

// org.json 在纯 JVM 单测里是桩实现，走 Robolectric 才有真的 JSONObject。
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [34])
class UpdateCheckTest {
    private val pair: KeyPair = KeyPairGenerator.getInstance("RSA")
        .apply { initialize(2048) }
        .generateKeyPair()

    private fun publicPem(key: PublicKey = pair.public): String =
        "-----BEGIN PUBLIC KEY-----\n" +
            Base64.getEncoder().encodeToString(key.encoded) +
            "\n-----END PUBLIC KEY-----\n"

    private fun sign(
        payload: String,
        privateKey: PrivateKey = pair.private,
        typ: String = "connect-hub-update+jwt",
        alg: String = "RS256",
    ): String {
        val header = """{"alg":"$alg","kid":"test","typ":"$typ"}"""
        val h = Base64.getUrlEncoder().withoutPadding().encodeToString(header.toByteArray())
        val p = Base64.getUrlEncoder().withoutPadding().encodeToString(payload.toByteArray())
        val signer = Signature.getInstance("SHA256withRSA").apply {
            initSign(privateKey)
            update("$h.$p".toByteArray(Charsets.US_ASCII))
        }
        val s = Base64.getUrlEncoder().withoutPadding().encodeToString(signer.sign())
        return "$h.$p.$s"
    }

    private fun payload(
        version: String = "0.4.0",
        url: String = "https://cf-auth.ehzyil.cc.cd/api/public/desktop-updates/download?product=connect-hub-desktop",
        platform: String = "android",
        arch: String = "arm64",
    ): String = JSONObject().apply {
        put("iss", "https://cf-auth.ehzyil.cc.cd")
        put("product", "connect-hub-desktop")
        put("channel", "stable")
        put("platform", platform)
        put("arch", arch)
        put("version", version)
        put("url", url)
        put("size", 35519303L)
        put("notes", "## Connect Hub v0.4.0\n\n- 修复上传速度")
    }.toString()

    private fun envelope(jws: String): String = JSONObject().put("manifest", jws).toString()

    @Test
    fun versionOrderingMatchesDesktopRules() {
        assertTrue(UpdateCheck.isNewer("0.4.0", "0.3.3"))
        assertFalse(UpdateCheck.isNewer("0.3.3", "0.3.3"))
        assertFalse(UpdateCheck.isNewer("0.3.2", "0.3.3"))
        assertTrue(UpdateCheck.isNewer("0.10.0", "0.9.0"))
        assertTrue(UpdateCheck.isNewer("0.4.0", "0.4.0-beta.1"))
        assertFalse(UpdateCheck.isNewer("0.4.0-beta.1", "0.4.0"))
        assertTrue(UpdateCheck.isNewer("v0.4.0", "0.3.3"))
    }

    @Test
    fun promptsOnlyForNewerAndNotDismissed() {
        assertTrue(UpdateCheck.shouldPrompt("0.4.0", "0.3.3", null))
        assertFalse(UpdateCheck.shouldPrompt("0.4.0", "0.3.3", "0.4.0"))
        assertFalse(UpdateCheck.shouldPrompt("0.3.3", "0.3.3", null))
        // 点过稍后的那个版本被跳过，不影响更后面的新版本。
        assertTrue(UpdateCheck.shouldPrompt("0.5.0", "0.3.3", "0.4.0"))
    }

    @Test
    fun manifestUrlCarriesProductPlatformArchChannel() {
        val url = UpdateCheck.manifestUrl("https://example.com/api/public/desktop-updates", "connect-hub-desktop", "stable")
        assertTrue(url.startsWith("https://example.com/api/public/desktop-updates?"))
        assertTrue(url.contains("product=connect-hub-desktop"))
        assertTrue(url.contains("platform=android"))
        assertTrue(url.contains("arch=arm64"))
        assertTrue(url.contains("channel=stable"))
    }

    @Test
    fun acceptsManifestSignedByItsOwnKey() {
        val body = UpdateCheck.verifyManifest(sign(payload()), publicPem())
        assertEquals("0.4.0", JSONObject(body).getString("version"))
    }

    @Test
    fun rejectsTamperedPayloadAndForeignKey() {
        val jws = sign(payload()).split(".")
        val tampered = "${jws[0]}.${Base64.getUrlEncoder().withoutPadding()
            .encodeToString(payload(version = "9.9.9").toByteArray())}.${jws[2]}"
        try {
            UpdateCheck.verifyManifest(tampered, publicPem())
            fail("被改过的载荷应当验签失败")
        } catch (expected: IllegalArgumentException) {
            assertTrue(expected.message.orEmpty().contains("签名"))
        }

        val other = KeyPairGenerator.getInstance("RSA").apply { initialize(2048) }.generateKeyPair()
        try {
            UpdateCheck.verifyManifest(sign(payload()), publicPem(other.public))
            fail("换一把公钥应当验签失败")
        } catch (expected: IllegalArgumentException) {
            assertTrue(expected.message.orEmpty().contains("签名"))
        }
    }

    @Test
    fun rejectsUnexpectedHeader() {
        for (jws in listOf(sign(payload(), typ = "JWT"), sign(payload(), alg = "HS256"))) {
            try {
                UpdateCheck.verifyManifest(jws, publicPem())
                fail("异常 header 应当被拒绝")
            } catch (expected: IllegalArgumentException) {
                assertTrue(expected.message.orEmpty().isNotEmpty())
            }
        }
    }

    @Test
    fun checkReturnsOnlyNewerReleases() {
        val body = envelope(sign(payload(version = "0.4.0")))
        val older = UpdateCheck.check(
            current = "0.4.0", endpoint = "https://example.com/api/public/desktop-updates",
            product = "connect-hub-desktop", channel = "stable", publicKey = publicPem(),
        ) { body }
        assertNull("同版本不应提示", older)

        val newer = UpdateCheck.check(
            current = "0.3.3", endpoint = "https://example.com/api/public/desktop-updates",
            product = "connect-hub-desktop", channel = "stable", publicKey = publicPem(),
        ) { body }
        assertEquals("0.4.0", newer?.version)
        assertEquals(35519303L, newer?.size ?: -1L)
    }

    @Test
    fun checkIgnoresInvalidManifests() {
        // 签名不对、平台不对、下载地址不是 https，都当作「没有更新」。
        val cases = listOf(
            envelope(sign(payload(), privateKey = KeyPairGenerator.getInstance("RSA")
                .apply { initialize(2048) }.generateKeyPair().private)),
            envelope(sign(payload(platform = "windows"))),
            envelope(sign(payload(url = "http://example.com/app.apk"))),
            JSONObject().put("manifest", "").toString(),
        )
        for (body in cases) {
            assertNull(UpdateCheck.check(
                current = "0.3.3", endpoint = "https://example.com/api/public/desktop-updates",
                product = "connect-hub-desktop", channel = "stable", publicKey = publicPem(),
            ) { body })
        }
    }

    // Gradle 从 packaging/desktop-license/hub-license.json 生成这三个字段。这里把它们
    // 钉住：配置没读进来时 UPDATE_ENDPOINT 会是空串，检查更新会静默不生效，
    // 而其它用例都显式传参，只有这条能发现。
    @Test
    fun buildConfigCarriesTheProductionUpdateSource() {
        assertTrue(UpdateCheck.enabled())
        assertEquals("https://cf-auth.ehzyil.cc.cd/api/public/desktop-updates", BuildConfig.UPDATE_ENDPOINT)
        assertEquals("connect-hub-desktop", BuildConfig.UPDATE_PRODUCT)
        assertEquals("stable", BuildConfig.UPDATE_CHANNEL)
        assertTrue(BuildConfig.UPDATE_PUBLIC_KEY.startsWith("-----BEGIN PUBLIC KEY-----"))
        assertTrue(BuildConfig.UPDATE_PUBLIC_KEY.contains("-----END PUBLIC KEY-----"))
    }

    @Test
    fun disabledWithoutEndpointOrKey() {
        assertFalse(UpdateCheck.enabled(endpoint = "", publicKey = publicPem()))
        assertFalse(UpdateCheck.enabled(endpoint = "https://example.com", publicKey = ""))
        assertTrue(UpdateCheck.enabled(endpoint = "https://example.com", publicKey = publicPem()))
    }
}
