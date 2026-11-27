import groovy.json.JsonSlurper

pluginManagement {
    val inputs = groovy.json.JsonSlurper().parse(file("../packaging/build-inputs.json")) as Map<*, *>
    val androidInputs = inputs["android"] as Map<*, *>
    check(JavaVersion.current().majorVersion.toInt() == (androidInputs["jdk"] as Number).toInt()) {
        "Android builds require the JDK major version pinned in packaging/build-inputs.json"
    }
    check(gradle.gradleVersion == androidInputs["gradle"].toString()) { "Gradle version does not match the source lock" }
    val wrapper = java.util.Properties().apply { file("gradle/wrapper/gradle-wrapper.properties").inputStream().use { load(it) } }
    check(wrapper.getProperty("distributionSha256Sum") == androidInputs["gradle_sha256"]) { "Gradle wrapper checksum does not match the source lock" }
    repositories {
        google()
        mavenCentral()
        gradlePluginPortal()
    }
    plugins {
        id("com.android.application") version androidInputs["agp"].toString()
        id("org.jetbrains.kotlin.android") version androidInputs["kotlin"].toString()
        id("org.jetbrains.kotlin.plugin.compose") version androidInputs["kotlin"].toString()
    }
}

dependencyResolutionManagement {
    repositoriesMode.set(RepositoriesMode.FAIL_ON_PROJECT_REPOS)
    repositories {
        google()
        mavenCentral()
    }
}

rootProject.name = "ConnectHubAndroid"
include(":app")
