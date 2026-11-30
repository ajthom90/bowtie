import org.jetbrains.kotlin.gradle.dsl.JvmTarget

plugins {
    alias(libs.plugins.android.application)
    alias(libs.plugins.kotlin.android)
    alias(libs.plugins.compose.compiler)
}

android {
    namespace = "app.bowtie"
    compileSdk = libs.versions.compileSdk.get().toInt()

    defaultConfig {
        applicationId = "app.bowtie"
        minSdk = libs.versions.minSdkApp.get().toInt()
        targetSdk = libs.versions.targetSdk.get().toInt()
        versionCode = rootProject.extra["bowtieVersionCode"] as Int
        versionName = rootProject.extra["bowtieVersionName"] as String
        testInstrumentationRunner = "androidx.test.runner.AndroidJUnitRunner"
    }

    signingConfigs {
        // Release signing only when BOWTIE_KEYSTORE_* env vars are present.
        // Debug key fallback otherwise (never commit a keystore).
        // Env names match release.yml: FILE / PASSWORD / ALIAS / KEY_PASSWORD.
        val keystoreFile = System.getenv("BOWTIE_KEYSTORE_FILE")
        val keystorePassword = System.getenv("BOWTIE_KEYSTORE_PASSWORD")
        val keyAlias = System.getenv("BOWTIE_KEYSTORE_ALIAS")
        val keyPassword = System.getenv("BOWTIE_KEYSTORE_KEY_PASSWORD")
        if (
            !keystoreFile.isNullOrBlank() &&
            !keystorePassword.isNullOrBlank() &&
            !keyAlias.isNullOrBlank() &&
            !keyPassword.isNullOrBlank()
        ) {
            create("release") {
                storeFile = file(keystoreFile)
                storePassword = keystorePassword
                this.keyAlias = keyAlias
                this.keyPassword = keyPassword
            }
        }
    }

    buildTypes {
        release {
            isMinifyEnabled = false
            proguardFiles(
                getDefaultProguardFile("proguard-android-optimize.txt"),
                "proguard-rules.pro",
            )
            // Prefer env-backed release keystore; fall back to debug for local assembleRelease.
            // BOWTIE_VERSION marks a versioned (CI release) build: never let that ship
            // debug-signed, or existing installs can't update over it.
            val releaseSigning = signingConfigs.findByName("release")
            if (releaseSigning == null && !System.getenv("BOWTIE_VERSION").isNullOrBlank()) {
                throw GradleException(
                    "BOWTIE_VERSION is set but BOWTIE_KEYSTORE_FILE / _PASSWORD / _ALIAS / " +
                        "_KEY_PASSWORD are not all set. Refusing to sign a versioned release " +
                        "with the debug key.",
                )
            }
            signingConfig = releaseSigning ?: signingConfigs.getByName("debug")
        }
    }

    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
        isCoreLibraryDesugaringEnabled = true
    }

    buildFeatures {
        compose = true
    }

    packaging {
        resources {
            excludes += "/META-INF/{AL2.0,LGPL2.1}"
        }
    }
}

kotlin {
    compilerOptions {
        jvmTarget.set(JvmTarget.JVM_17)
    }
}

dependencies {
    coreLibraryDesugaring(libs.desugar.jdk.libs)

    implementation(project(":core"))
    // OkHttp types surface in AppViewModel (clientFactory / healthClient); core does not export api.
    implementation(libs.okhttp)

    implementation(libs.androidx.core.ktx)
    implementation(libs.androidx.activity.compose)
    implementation(libs.androidx.lifecycle.runtime.ktx)
    implementation(libs.androidx.lifecycle.runtime.compose)
    implementation(libs.androidx.lifecycle.viewmodel.compose)

    implementation(platform(libs.compose.bom))
    implementation(libs.compose.ui)
    implementation(libs.compose.ui.tooling.preview)
    implementation(libs.compose.material3)
    implementation(libs.compose.foundation)
    debugImplementation(libs.compose.ui.tooling)

    implementation(libs.media3.exoplayer)
    implementation(libs.media3.exoplayer.hls)
    implementation(libs.media3.ui)

    implementation(libs.kotlinx.coroutines.android)

    testImplementation(libs.junit)
    testImplementation(libs.kotlinx.coroutines.test)
    testImplementation(libs.turbine)
    testImplementation(libs.okhttp)
    testImplementation(libs.okhttp.mockwebserver)
}
