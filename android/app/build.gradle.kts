import groovy.json.JsonOutput
import groovy.json.JsonSlurper
import java.security.MessageDigest
import java.util.concurrent.TimeUnit

plugins {
    id("com.android.application")
    id("org.jetbrains.kotlin.android")
    id("org.jetbrains.kotlin.plugin.compose")
}

val repositoryRoot = rootDir.parentFile
val lock = JsonSlurper().parse(repositoryRoot.resolve("packaging/build-inputs.json")) as Map<*, *>
val mobile = lock["android"] as Map<*, *>

// 更新清单的地址与验签公钥直接来自打包配置，Kotlin 侧只认 BuildConfig，
// 不把 issuer 和公钥再抄一份（抄两份迟早会有一份忘了改）。
val updateConfig = runCatching {
    JsonSlurper().parse(repositoryRoot.resolve("packaging/desktop-license/hub-license.json")) as Map<*, *>
}.getOrNull()
val updateIssuer = (updateConfig?.get("issuer") as? String).orEmpty().trimEnd('/')
val updateProduct = (updateConfig?.get("product") as? String)
    ?: (updateConfig?.get("serviceId") as? String) ?: "connect-hub-desktop"
val updatePublicKey = ((updateConfig?.get("publicKeys") as? List<*>)?.firstOrNull() as? String).orEmpty()
val nativeOutput = repositoryRoot.resolve("build/android/core")
val signingEnvironment = listOf(
    "CONNECT_HUB_ANDROID_KEYSTORE", "CONNECT_HUB_ANDROID_STORE_PASSWORD",
    "CONNECT_HUB_ANDROID_KEY_ALIAS", "CONNECT_HUB_ANDROID_KEY_PASSWORD",
).associateWith { providers.environmentVariable(it).orNull }
val externalSigning = signingEnvironment.values.any { it != null }
val externalKeystore = if (externalSigning) {
    check(signingEnvironment.values.all { !it.isNullOrBlank() }) {
        "External Android signing requires all four CONNECT_HUB_ANDROID signing variables"
    }
    val candidate = File(signingEnvironment.getValue("CONNECT_HUB_ANDROID_KEYSTORE")!!)
    check(candidate.isAbsolute && candidate.isFile) { "Android signing requires an existing absolute keystore path" }
    candidate.canonicalFile.also {
        check(!it.toPath().startsWith(repositoryRoot.canonicalFile.toPath())) {
            "Android signing material must be stored outside the source repository"
        }
    }
} else null
check(providers.gradleProperty("requireReleaseSigning").orNull != "true" || externalSigning) {
    "A signed Android candidate was requested without external signing configuration"
}

val buildProbeNative by tasks.registering(Exec::class) {
    workingDir(repositoryRoot)
    val arguments = mutableListOf(
        providers.environmentVariable("GO").orElse("go").get(), "run", "./scripts/buildtool", "-os", "android", "-arch", "arm64",
        "-profile", "android-core", "-out", nativeOutput.absolutePath,
    )
    if (providers.gradleProperty("developmentNative").orNull == "true") arguments.add("-development")
    commandLine(arguments)
    environment("GOWORK", "off")
    environment("GOTOOLCHAIN", "local")
    // The source receipt includes git state, so never reuse an unchecked receipt.
    outputs.upToDateWhen { false }
}

val verifyNativeBundle by tasks.registering {
    dependsOn(buildProbeNative)
    doLast {
        val receipt = nativeOutput.resolve("build-manifest.json")
        check(receipt.isFile && receipt.length() in 1..65536) { "Missing or invalid native build receipt; build the android-core profile first" }
        val manifest = JsonSlurper().parse(receipt) as Map<*, *>
        check(manifest["schema"] == 2 && manifest["target"] == "android/arm64") { "Incompatible native build receipt" }
        fun digest(file: File) = MessageDigest.getInstance("SHA-256").digest(file.readBytes()).joinToString("") { "%02x".format(it) }
        check(manifest["inputs_sha256"] == digest(repositoryRoot.resolve("packaging/build-inputs.json"))) { "Native inputs changed; rebuild the android-core profile" }
        val hashes = manifest["sha256"] as? Map<*, *> ?: error("Native receipt has no hashes")
        for (name in listOf("libandroid_probe.so", "libapp_core.so", "libconnect_hub_worker.so")) {
            val path = "jniLibs/arm64-v8a/$name"
            val binary = nativeOutput.resolve(path)
            check(binary.isFile && binary.length() in 1..(128L shl 20)) { "Missing native component: $name" }
            check(hashes[path] == digest(binary)) { "Native checksum mismatch: $name" }
        }
    }
}

val probeAssets by tasks.registering(Sync::class) {
    dependsOn(verifyNativeBundle)
    from(nativeOutput) { include("build-manifest.json") }
    into(layout.buildDirectory.dir("generated/probeAssets"))
}

android {
    namespace = "io.github.ehzyil.connecthub"
    compileSdk = (mobile["compile_sdk"] as Number).toInt()
    buildToolsVersion = mobile["build_tools"].toString()

    defaultConfig {
        applicationId = "io.github.ehzyil.connecthub"
        minSdk = (mobile["min_sdk"] as Number).toInt()
        targetSdk = (mobile["target_sdk"] as Number).toInt()
        versionCode = 15
        versionName = "0.3.10"
        ndk { abiFilters += "arm64-v8a" }
        buildConfigField("String", "UPDATE_ENDPOINT", JsonOutput.toJson(
            if (updateIssuer.isEmpty()) "" else "$updateIssuer/api/public/desktop-updates"))
        buildConfigField("String", "UPDATE_PRODUCT", JsonOutput.toJson(updateProduct))
        buildConfigField("String", "UPDATE_PUBLIC_KEY", JsonOutput.toJson(updatePublicKey))
        buildConfigField("String", "UPDATE_CHANNEL", JsonOutput.toJson("stable"))
        testInstrumentationRunner = "androidx.test.runner.AndroidJUnitRunner"
    }
    buildFeatures { compose = true; buildConfig = true }
    testOptions { unitTests.isIncludeAndroidResources = true }
    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }
    sourceSets["main"].jniLibs.srcDir(nativeOutput.resolve("jniLibs"))
    sourceSets["main"].assets.srcDir(layout.buildDirectory.dir("generated/probeAssets"))
    sourceSets["test"].resources.srcDir(repositoryRoot.resolve("internal/library/testdata"))
    sourceSets["test"].resources.srcDir(repositoryRoot.resolve("internal/accesslog/testdata"))
    sourceSets["test"].resources.srcDir(repositoryRoot.resolve("internal/catalog/testdata"))
    packaging {
        jniLibs {
            useLegacyPackaging = true
            keepDebugSymbols += "**/libandroid_probe.so"
            keepDebugSymbols += "**/libapp_core.so"
            keepDebugSymbols += "**/libconnect_hub_worker.so"
        }
    }
    if (externalSigning) {
        signingConfigs.create("externalTest") {
            storeFile = externalKeystore
            storePassword = signingEnvironment.getValue("CONNECT_HUB_ANDROID_STORE_PASSWORD")
            keyAlias = signingEnvironment.getValue("CONNECT_HUB_ANDROID_KEY_ALIAS")
            keyPassword = signingEnvironment.getValue("CONNECT_HUB_ANDROID_KEY_PASSWORD")
        }
    }
    buildTypes {
        release {
            isMinifyEnabled = false
            if (externalSigning) signingConfig = signingConfigs.getByName("externalTest")
        }
    }
}

kotlin {
    compilerOptions { jvmTarget.set(org.jetbrains.kotlin.gradle.dsl.JvmTarget.JVM_17) }
}

tasks.named("preBuild") { dependsOn(probeAssets) }

dependencies {
    implementation("androidx.core:core-ktx:${mobile["core"]}")
    implementation("androidx.activity:activity-compose:${mobile["activity"]}")
    implementation(platform("androidx.compose:compose-bom:${mobile["compose_bom"]}"))
    implementation("androidx.compose.material3:material3")
    implementation("androidx.compose.material:material-icons-core")
    implementation("androidx.compose.ui:ui")
    implementation("org.jetbrains.kotlinx:kotlinx-coroutines-android:${mobile["coroutines"]}")
    androidTestImplementation("androidx.test:runner:${mobile["test_runner"]}")
    androidTestImplementation("androidx.test.ext:junit:${mobile["test_junit"]}")
    androidTestImplementation(platform("androidx.compose:compose-bom:${mobile["compose_bom"]}"))
    androidTestImplementation("androidx.compose.ui:ui-test-junit4")
    testImplementation("org.robolectric:robolectric:${mobile["robolectric"]}")
    testImplementation("androidx.compose.ui:ui-test-junit4")
    debugImplementation("androidx.compose.ui:ui-test-manifest")
}

fun registerReceipt(taskName: String, variant: String) = tasks.register(taskName) {
    val title = variant.replaceFirstChar { it.uppercase() }
    val signed = variant == "debug" || externalSigning
    dependsOn("assemble$title")
    doLast {
        fun sha256(file: File) = MessageDigest.getInstance("SHA-256")
            .digest(file.readBytes()).joinToString("") { "%02x".format(it) }
        val apkName = if (variant == "debug") "app-debug.apk" else if (signed) "app-release.apk" else "app-release-unsigned.apk"
        val apk = layout.buildDirectory.file("outputs/apk/$variant/$apkName").get().asFile
        val manifest = layout.buildDirectory.file("intermediates/merged_manifests/$variant/process${title}Manifest/AndroidManifest.xml").get().asFile
        val nativeReceipt = nativeOutput.resolve("build-manifest.json")
        val output = nativeOutput.resolve(if (variant == "release") "apk-release-receipt.json" else "apk-receipt.json")
        check(!output.exists() || output.delete()) { "Cannot remove the previous APK receipt" }
        val certificate = if (signed) {
            val verifier = androidComponents.sdkComponents.sdkDirectory.get().asFile
                .resolve("build-tools/${mobile["build_tools"]}/lib/apksigner.jar")
            check(verifier.isFile) { "The locked Android build-tools must provide apksigner" }
            val javaName = if (System.getProperty("os.name").startsWith("Windows")) "java.exe" else "java"
            val verifierJava = File(System.getProperty("java.home"), "bin/$javaName")
            val report = temporaryDir.resolve("signature.txt")
            val process = ProcessBuilder(verifierJava.absolutePath, "-jar", verifier.absolutePath,
                "verify", "--verbose", "--print-certs", apk.absolutePath)
                .redirectErrorStream(true).redirectOutput(report).apply {
                    environment().keys.removeAll { it.startsWith("CONNECT_HUB_ANDROID_") }
                }.start()
            try {
                if (!process.waitFor(30, TimeUnit.SECONDS)) {
                    process.destroyForcibly()
                    error("APK signature verification timed out")
                }
                check(process.exitValue() == 0) { "APK signature verification failed" }
                val fingerprints = Regex("(?m)^Signer #[0-9]+ certificate SHA-256 digest: ([a-fA-F0-9]{64})\\s*$")
                    .findAll(report.readText()).map { it.groupValues[1].lowercase() }.toList()
                check(fingerprints.size == 1) { "APK must have exactly one verified signing certificate" }
                fingerprints.single()
            } finally {
                report.delete()
            }
        } else null
        val receipt = mapOf(
            "schema" to 1,
            "stage" to "android-core-$variant",
            "signing" to if (variant == "debug") "debug_only" else if (signed) "external_test_candidate" else "unsigned_candidate",
            "signature_verified" to signed,
            "signer_certificate_sha256" to certificate,
            "device_validation" to "not_performed",
            "gateway_validation" to "not_performed",
            "release_approved" to false,
            "gradle" to gradle.gradleVersion,
            "jdk" to System.getProperty("java.runtime.version"),
            "jdk_vendor" to System.getProperty("java.vendor"),
            "android_inputs" to mobile,
            "inputs_sha256" to sha256(repositoryRoot.resolve("packaging/build-inputs.json")),
            "native_receipt_sha256" to sha256(nativeReceipt),
            "merged_manifest_sha256" to sha256(manifest),
            "apk" to apk.name,
            "apk_sha256" to sha256(apk),
        )
        output.writeText(
            groovy.json.JsonOutput.prettyPrint(groovy.json.JsonOutput.toJson(receipt)) + "\n",
        )
    }
}

registerReceipt("probeReceipt", "debug") // Keep the original developer entry compatible.
registerReceipt("releaseReceipt", "release")
