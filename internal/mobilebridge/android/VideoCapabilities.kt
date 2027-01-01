package dev.mygo

import android.media.MediaCodecInfo
import android.media.MediaCodecInfo.CodecProfileLevel as Profile
import android.media.MediaCodecList
import android.os.Build
import android.view.Display
import org.json.JSONObject

// Capture only the active window's display on the UI thread. The supported
// HDR types describe a request we could make, not the signal on the wire.
@Suppress("DEPRECATION")
internal fun displayCapabilities(display: Display?): JSONObject {
    val result = JSONObject()
    if (display == null || !display.isValid) return result
    runCatching {
        result.put("displayID", "android-" + display.displayId)
        val hz = display.refreshRate
        if (hz.isFinite() && hz > 0) result.put("refreshHz", hz.toDouble())
        if (Build.VERSION.SDK_INT >= 24) {
            val caps = display.hdrCapabilities
            val types = if (Build.VERSION.SDK_INT >= 34) display.mode.supportedHdrTypes else caps.supportedHdrTypes
            result.put("hdr", types.isNotEmpty())
            result.put("pq", Display.HdrCapabilities.HDR_TYPE_HDR10 in types ||
                Display.HdrCapabilities.HDR_TYPE_HDR10_PLUS in types)
            result.put("hlg", Display.HdrCapabilities.HDR_TYPE_HLG in types)
            result.put("dv", Display.HdrCapabilities.HDR_TYPE_DOLBY_VISION in types)
            val peak = caps.desiredMaxLuminance
            if (peak.isFinite() && peak > 0) result.put("peakNits", peak.toDouble())
        }
    }
    return result
}

// Null means Android cannot express the requested profile. An empty set
// means a codec-only query. Keep HDR variants of Main10 distinct from DV.
internal fun requestedProfiles(codec: String, name: String, depth: Int): Set<Int>? {
    val p = name.lowercase().filter { it.isLetterOrDigit() }
    if (depth == 0 && p.isEmpty()) return emptySet()
    return when (codec) {
        "h264" -> when {
            p == "high10" || p == "high10intra" || p == "hi10p" || (p.isEmpty() && depth == 10) ->
                setOf(Profile.AVCProfileHigh10)
            depth > 8 -> null
            p == "baseline" -> setOf(Profile.AVCProfileBaseline)
            p == "constrainedbaseline" -> setOf(Profile.AVCProfileConstrainedBaseline, Profile.AVCProfileBaseline)
            p == "main" -> setOf(Profile.AVCProfileMain)
            p == "high" -> setOf(Profile.AVCProfileHigh)
            else -> null
        }
        "hevc" -> when {
            depth > 10 -> null
            p == "main10" || (p.isEmpty() && depth == 10) ->
                setOf(Profile.HEVCProfileMain10, Profile.HEVCProfileMain10HDR10, Profile.HEVCProfileMain10HDR10Plus)
            p == "main" && depth <= 8 -> setOf(Profile.HEVCProfileMain)
            else -> null
        }
        "vp9" -> when {
            depth > 10 -> null
            p == "profile2" || p == "2" -> setOf(Profile.VP9Profile2, Profile.VP9Profile2HDR, Profile.VP9Profile2HDR10Plus)
            (p == "profile0" || p == "0") && depth <= 8 -> setOf(Profile.VP9Profile0)
            else -> null
        }
        "av1" -> when {
            p !in setOf("", "main", "0", "profile0") -> null
            depth == 10 -> setOf(Profile.AV1ProfileMain10, Profile.AV1ProfileMain10HDR10, Profile.AV1ProfileMain10HDR10Plus)
            depth == 8 -> setOf(Profile.AV1ProfileMain8)
            else -> null
        }
        else -> null
    }
}

private fun MediaCodecInfo.isVideoHardware(): Boolean? {
    if (isEncoder) return false
    if (Build.VERSION.SDK_INT >= 29) return isHardwareAccelerated && !isSoftwareOnly
    val n = name.lowercase()
    if (n.startsWith("omx.google.") || n.startsWith("c2.android.") || n.startsWith("c2.google.") ||
        n.startsWith("omx.ffmpeg.") || n.contains(".sw.")) return false
    // Older APIs have no affirmative hardware flag. A vendor name alone
    // cannot prove hardware support for a specific profile.
    return null
}

internal fun queryDecoders(args: JSONObject, result: JSONObject): JSONObject {
    val infos = runCatching { MediaCodecList(MediaCodecList.REGULAR_CODECS).codecInfos }.getOrNull() ?: return result
    val width = args.optInt("width")
    val height = args.optInt("height")
    val fps = args.optDouble("fps", 0.0)
    val dvProfile = args.optInt("dvProfile")
    val dvLevel = args.optInt("dvLevel")
    val codec = args.optString("codec")
    fun check(key: String, mime: String, profiles: Set<Int>?, nativeProfile: Int = 0) {
        if (profiles == null) return
        var uncertain = false
        for (info in infos) {
            try {
                val hardware = info.isVideoHardware()
                if (hardware == false) continue
                val type = info.supportedTypes.firstOrNull { it.equals(mime, true) } ?: continue
                val caps = info.getCapabilitiesForType(type)
                val video = caps.videoCapabilities
                if (video == null || (profiles.isNotEmpty() && caps.profileLevels.isEmpty())) {
                    uncertain = true
                    continue
                }
                if (profiles.isNotEmpty() && caps.profileLevels.none { it.profile in profiles }) continue
                if (nativeProfile != 0 && dvLevel > 0) {
                    // MediaCodec represents the ordered DV levels 1..12 as
                    // single flags. Later or unreported levels are unknown.
                    val levels = caps.profileLevels.filter { it.profile in profiles }.map { it.level }
                    if (dvLevel > 12 || levels.any { it <= 0 }) {
                        uncertain = true
                        continue
                    }
                    if (levels.none { it >= (1 shl (dvLevel - 1)) }) continue
                }
                if (width > 0 && height > 0) {
                    if (!video.isSizeSupported(width, height)) continue
                    if (fps > 0 && !video.areSizeAndRateSupported(width, height, fps)) continue
                } else if (width > 0 || height > 0 || fps > 0) {
                    uncertain = true
                    continue
                }
                if (hardware == null) {
                    uncertain = true
                    continue
                }
                result.put(key, true)
                if (nativeProfile == dvProfile || !result.has("decoder")) result.put("decoder", info.name)
                return
            } catch (_: RuntimeException) {
                uncertain = true
            }
        }
        if (!uncertain) result.put(key, false)
    }
    val mime = when (codec) {
        "h264" -> "video/avc"
        "hevc" -> "video/hevc"
        "vp9" -> "video/x-vnd.on2.vp9"
        "av1" -> "video/av01"
        else -> null
    }
    if (mime != null) check("hardware", mime, requestedProfiles(codec, args.optString("profile"), args.optInt("bitDepth")))
    val native = when (dvProfile) {
        5 -> Profile.DolbyVisionProfileDvheStn
        7 -> Profile.DolbyVisionProfileDvheDtb
        8 -> Profile.DolbyVisionProfileDvheSt
        else -> null
    }
    if (native != null && codec == "hevc") {
        check("nativeP" + dvProfile, "video/dolby-vision", setOf(native), dvProfile)
        if (dvProfile == 7) check("nativeP8", "video/dolby-vision", setOf(Profile.DolbyVisionProfileDvheSt), 8)
    }
    return result
}
