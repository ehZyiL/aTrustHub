import groovy.json.JsonSlurper
import java.security.MessageDigest

plugins {
    id("com.android.application")
    id("org.jetbrains.kotlin.android")
    id("org.jetbrains.kotlin.plugin.compose")
}

val repositoryRoot = rootDir.parentFile
val lock = JsonSlurper().parse(repositoryRoot.resolve("packaging/build-inputs.json")) as Map<*, *>
val mobile = lock["android"] as Map<*, *>
val nativeOutput = repositoryRoot.resolve("build/android/core")

val buildProbeNative by tasks.registering(Exec::class) {
    workingDir(repositoryRoot)
    val arguments = mutableListOf(
        "go", "run", "./scripts/buildtool", "-os", "android", "-arch", "arm64",
        "-profile", "android-core", "-out", nativeOutput.absolutePath,
    )
    if (providers.gradleProperty("developmentNative").orNull == "true") arguments.add("-development")
    commandLine(arguments)
    environment("GOWORK", "off")
    environment("GOTOOLCHAIN", "local")
    // The source receipt includes git state, so never reuse an unchecked receipt.
    outputs.upToDateWhen { false }
}

val probeAssets by tasks.registering(Sync::class) {
    dependsOn(buildProbeNative)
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
        versionCode = 1
        versionName = "0.1.0-core-debug"
        ndk { abiFilters += "arm64-v8a" }
        testInstrumentationRunner = "androidx.test.runner.AndroidJUnitRunner"
    }
    buildFeatures { compose = true }
    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }
    sourceSets["main"].jniLibs.srcDir(nativeOutput.resolve("jniLibs"))
    sourceSets["main"].assets.srcDir(layout.buildDirectory.dir("generated/probeAssets"))
    packaging {
        jniLibs {
            useLegacyPackaging = true
            keepDebugSymbols += "**/libandroid_probe.so"
            keepDebugSymbols += "**/libapp_core.so"
            keepDebugSymbols += "**/libconnect_hub_worker.so"
        }
    }
    buildTypes {
        release {
            isMinifyEnabled = false
            // A release signing key is supplied externally at the release stage.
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
    implementation("androidx.compose.ui:ui")
    implementation("org.jetbrains.kotlinx:kotlinx-coroutines-android:${mobile["coroutines"]}")
}

tasks.register("probeReceipt") {
    dependsOn("assembleDebug")
    doLast {
        fun sha256(file: File) = MessageDigest.getInstance("SHA-256")
            .digest(file.readBytes()).joinToString("") { "%02x".format(it) }
        val apk = layout.buildDirectory.file("outputs/apk/debug/app-debug.apk").get().asFile
        val manifest = layout.buildDirectory.file("intermediates/merged_manifests/debug/processDebugManifest/AndroidManifest.xml").get().asFile
        val nativeReceipt = nativeOutput.resolve("build-manifest.json")
        val receipt = mapOf(
            "schema" to 1,
            "stage" to "android-core-debug",
            "device_validation" to "not_performed",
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
        nativeOutput.resolve("apk-receipt.json").writeText(
            groovy.json.JsonOutput.prettyPrint(groovy.json.JsonOutput.toJson(receipt)) + "\n",
        )
    }
}
