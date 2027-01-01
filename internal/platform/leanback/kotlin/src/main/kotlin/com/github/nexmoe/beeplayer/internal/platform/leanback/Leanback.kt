package com.github.nexmoe.beeplayer.internal.platform.leanback

import android.content.pm.PackageManager
import android.content.res.Configuration
import dev.mygo.Native

fun makeDevice(): Device = AndroidDevice()

private class AndroidDevice : Device {
    override fun isTelevision(): Boolean {
        val context = Native.context
        val mode = context.resources.configuration.uiMode and Configuration.UI_MODE_TYPE_MASK
        return mode == Configuration.UI_MODE_TYPE_TELEVISION ||
            context.packageManager.hasSystemFeature(PackageManager.FEATURE_LEANBACK)
    }
}
