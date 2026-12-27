plugins {
    kotlin("jvm") version "2.4.10"
}

repositories { mavenCentral() }

// AndroidClipDecoder.kt uses android.* platform classes. When an Android SDK platform jar is
// installed, include it in the host compile against that jar so its compile coverage is repeatable
// with `gradle test`; without the SDK the pure host tests still run unchanged.
val androidPlatformJar: File? = run {
    val sdk = System.getenv("ANDROID_HOME")?.takeIf { it.isNotBlank() }
        ?: System.getenv("ANDROID_SDK_ROOT")?.takeIf { it.isNotBlank() }
        ?: File(System.getProperty("user.home"), "Library/Android/sdk").path
    val dirs = File(sdk, "platforms").listFiles() ?: return@run null
    dirs.filter { it.isDirectory && it.name.startsWith("android-") }
        .map { File(it, "android.jar") }
        .filter { it.isFile }
        .sortedBy { Regex("android-([0-9]+)").find(it.parentFile.name)?.groupValues?.get(1)?.toIntOrNull() ?: -1 }
        .lastOrNull()
}

dependencies {
    implementation("org.jetbrains.kotlinx:kotlinx-coroutines-core:1.10.2")
    testImplementation("junit:junit:4.13.2")
    testImplementation("org.jetbrains.kotlinx:kotlinx-coroutines-test:1.10.2")
    if (androidPlatformJar != null) compileOnly(files(androidPlatformJar))
}

// Host-JVM tests for the deck's rules (journal, controller over a fake engine). The Android
// engine, Media3 and the media session stay in the APK's source set and are proved on the phone.
val hostSources = listOf("DeckContract.kt", "DeckEngine.kt", "DeckJournal.kt", "DeckState.kt", "DeckController.kt", "ClipFingerprint.kt", "ClipLocator.kt")
sourceSets {
    main {
        kotlin.setSrcDirs(listOf("../../mobile/exact-package/android"))
        kotlin.include(if (androidPlatformJar != null) hostSources + "AndroidClipDecoder.kt" else hostSources)
    }
    test {
        kotlin.setSrcDirs(listOf("kotlin"))
    }
}

kotlin { jvmToolchain(21) }

val androidClipDecoderCoverage = tasks.register("androidClipDecoderCoverage") {
    group = "verification"
    description = "Verify AndroidClipDecoder.kt was compiled against the installed Android SDK platform jar"
    dependsOn("compileKotlin")
    doLast {
        if (androidPlatformJar == null) {
            logger.lifecycle("AndroidClipDecoder compile coverage skipped: no Android SDK platform android.jar found")
            return@doLast
        }
        val classes = layout.buildDirectory.dir("classes/kotlin/main/choir/autoradio/AndroidClipDecoder.class").get().asFile
        if (!classes.isFile) {
            throw org.gradle.api.GradleException("AndroidClipDecoder.kt did not compile into ${classes.path}")
        }
        logger.lifecycle("AndroidClipDecoder.kt compiled against Android SDK platform ${androidPlatformJar.parentFile.name}/android.jar")
    }
}

tasks.named("test") { dependsOn(androidClipDecoderCoverage) }
