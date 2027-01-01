plugins {
    id("com.android.library")
    id("org.jetbrains.kotlin.android")
}

// MyGo includes local native modules directly in its Android Gradle project.
// beta.15 references @xml/mygo_network_security when cleartextLocalhost is
// set. Supply the API 26+ variant, leaving the generated host untouched.
val media = file("../../../../deps/android-arm64")
val generated = layout.buildDirectory.dir("generated/beeplayer")
val packageMedia by tasks.registering(Sync::class) {
    into(generated)
    from("../../../../assets/android/network_security_config.xml") {
        into("res/xml-v26")
        rename { "mygo_network_security.xml" }
    }
    from(media.resolve("MediaNotices")) { into("assets/resources/MediaNotices") }
    doFirst {
        check(media.resolve("jniLibs/arm64-v8a/libmpv.so").isFile) {
            "Run scripts/build_lgpl_android.sh before packaging BeePlayer"
        }
    }
}

android {
    namespace = "com.github.nexmoe.beeplayer.internal.platform.leanback"
    sourceSets.getByName("main") {
        jniLibs.srcDir(media.resolve("jniLibs"))
        res.srcDir(generated.map { it.dir("res") })
        assets.srcDir(generated.map { it.dir("assets") })
    }
}

tasks.named("preBuild").configure { dependsOn(packageMedia) }
