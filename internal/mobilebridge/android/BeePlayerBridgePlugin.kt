package dev.mygo

import android.app.Activity
import android.app.Application
import android.app.UiModeManager
import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.content.IntentFilter
import android.content.pm.PackageManager
import android.content.res.Configuration
import android.media.AudioAttributes
import android.media.AudioDeviceInfo
import android.media.AudioFocusRequest
import android.media.AudioFormat
import android.media.AudioManager
import android.media.MediaCodecList
import android.net.Uri
import android.os.Build
import android.os.Bundle
import android.os.Handler
import android.os.Looper
import android.provider.Settings
import android.view.InputDevice
import android.view.KeyEvent
import android.view.Window
import androidx.documentfile.provider.DocumentFile
import java.io.FileNotFoundException
import java.util.concurrent.Executors
import kotlin.math.roundToInt
import org.json.JSONArray
import org.json.JSONObject

private const val pluginID = "beeplayer"

class BeePlayerBridgePlugin : MyGoPlugin {
    private val context = PluginHost.context
    private val resolver = context.contentResolver
    private val audio = context.getSystemService(Context.AUDIO_SERVICE) as AudioManager
    private val workers = Executors.newFixedThreadPool(2)
    private val views = linkedMapOf<Long, MPVSurfaceView>()
    private var focused = false
    private var preferredRate = 0f
    private val focus = AudioFocusRequest.Builder(AudioManager.AUDIOFOCUS_GAIN)
        .setAudioAttributes(AudioAttributes.Builder()
            .setUsage(AudioAttributes.USAGE_MEDIA)
            .setContentType(AudioAttributes.CONTENT_TYPE_MOVIE).build())
        .setWillPauseWhenDucked(true)
        .setOnAudioFocusChangeListener { change ->
            when (change) {
                AudioManager.AUDIOFOCUS_GAIN -> audioEvent("focusGained", false, true)
                AudioManager.AUDIOFOCUS_LOSS -> {
                    audioEvent("focusLost", true)
                    abandonFocus()
                }
                AudioManager.AUDIOFOCUS_LOSS_TRANSIENT, AudioManager.AUDIOFOCUS_LOSS_TRANSIENT_CAN_DUCK ->
                    audioEvent("focusInterrupted", true)
            }
        }.build()

    private val noisy = object : BroadcastReceiver() {
        override fun onReceive(context: Context, intent: Intent) {
            if (intent.action == AudioManager.ACTION_AUDIO_BECOMING_NOISY) audioEvent("unplugged", true)
        }
    }

    init {
        PluginHost.registerView(pluginID) { context, id, args ->
            MPVSurfaceView(context, args.getLong("token")).also {
                views[id] = it
                if (preferredRate > 0f) it.frameRate(preferredRate)
            }
        }
        // The process and its plugins survive Activity recreation.
        (context.applicationContext as Application).registerActivityLifecycleCallbacks(KeyForwarder())
        PluginHost.activity?.let { installKeys(it) }
    }

    private fun activity() = PluginHost.activity ?: throw PluginFailure("NoActivity")
    private fun activeView() = views.values.lastOrNull { it.holder.surface.isValid }
        ?: throw PluginFailure("NoView")

    override fun call(method: String, args: JSONObject, reply: PluginReply) {
        // PluginHost wraps uncaught exceptions with the generic "Exception"
        // code. Preserve the specific failures Go uses for capability checks.
        try {
            handle(method, args, reply)
        } catch (failure: PluginFailure) {
            reply.failure(failure)
        }
    }

    private fun handle(method: String, args: JSONObject, reply: PluginReply) {
        when (method) {
            "layout", "dispose", "setHDR", "setVideoPlane" -> {
                val id = args.getLong("id")
                val view = views[id] ?: throw PluginFailure("NoView")
                when (method) {
                    "layout" -> view.place(args)
                    "dispose" -> views.remove(id)?.dispose()
                    // mpv negotiates the Surface's colorspace on Android.
                    "setHDR" -> Unit
                    "setVideoPlane" -> view.plane(args.getInt("width"), args.getInt("height"))
                }
            }
            "requestAudioFocus" -> requestFocus()
            "abandonAudioFocus" -> abandonFocus()
            "audioSPDIF" -> return reply.success(surround())
            "isAndroidTV" -> return reply.success(isTelevision(context))
            "deviceName" -> {
                val globalName = if (Build.VERSION.SDK_INT >= 25) {
                    Settings.Global.getString(context.contentResolver, Settings.Global.DEVICE_NAME)?.trim().orEmpty()
                } else ""
                val fallback = buildString {
                    val mfr = Build.MANUFACTURER.orEmpty().trim()
                    val model = Build.MODEL.orEmpty().trim()
                    if (model.isEmpty()) {
                        append(if (mfr.isNotEmpty()) mfr else "Android")
                    } else if (mfr.isNotEmpty() && !model.startsWith(mfr, ignoreCase = true)) {
                        append(mfr).append(' ').append(model)
                    } else {
                        append(model)
                    }
                }
                return reply.success(if (globalName.isNotEmpty() && !globalName.equals("localhost", ignoreCase = true)) globalName else fallback)
            }
            "setFrameRate" -> {
                // FileLoaded can arrive before MyGo creates the video underlay.
                if (Build.VERSION.SDK_INT < 30) throw PluginFailure("Unsupported")
                preferredRate = args.getDouble("fps").toFloat()
                views.values.lastOrNull()?.frameRate(preferredRate)
            }
            "enterPiP" -> return BeePlayerPiPActivity.start(activity(), activeView(),
                args.getInt("width"), args.getInt("height"), reply)
            "brightness" -> {
                val level = activity().window.attributes.screenBrightness
                return reply.success(if (level >= 0f) level else
                    Settings.System.getInt(resolver, Settings.System.SCREEN_BRIGHTNESS, 128) / 255f)
            }
            "setBrightness" -> {
                val window = activity().window
                window.attributes = window.attributes.apply { screenBrightness = args.getDouble("value").toFloat() }
            }
            "volume" -> return reply.success(audio.getStreamVolume(AudioManager.STREAM_MUSIC).toDouble() /
                maxOf(1, audio.getStreamMaxVolume(AudioManager.STREAM_MUSIC)))
            "setVolume" -> audio.setStreamVolume(AudioManager.STREAM_MUSIC,
                (args.getDouble("value") * audio.getStreamMaxVolume(AudioManager.STREAM_MUSIC)).roundToInt(), 0)
            "pickDirectory" -> return pickDirectory(reply)
            "videoCapabilities" -> {
                val display = views.values.lastOrNull { it.isAttachedToWindow }?.display
                    ?: PluginHost.activity?.window?.decorView?.display
                val result = displayCapabilities(display)
                workers.execute {
                    try {
                        reply.success(queryDecoders(args, result))
                    } catch (_: RuntimeException) {
                        reply.success(result)
                    }
                }
                return
            }
            "hardwareDecoders", "listDocuments", "statDocument", "openDocument" -> {
                if (method == "hardwareDecoders" && Build.VERSION.SDK_INT < 29) throw PluginFailure("Unsupported")
                // Codecs and document providers can synchronously talk to
                // other processes. Keep the UI free to deliver surface loss.
                workers.execute {
                    try {
                        reply.success(if (method == "hardwareDecoders") decoders() else document(method, args))
                    } catch (e: Exception) {
                        val code = when (e) {
                            is SecurityException -> "Permission"
                            is FileNotFoundException -> "NotFound"
                            else -> "Native"
                        }
                        reply.failure(PluginFailure(code, e.toString()))
                    }
                }
                return
            }
            else -> throw PluginFailure("NoMethod", method)
        }
        reply.success(null)
    }

    private fun audioEvent(reason: String, pause: Boolean, resume: Boolean = false) {
        PluginHost.emit(pluginID, "audio", JSONObject().put("reason", reason)
            .put("pause", pause).put("mayResume", resume))
    }

    private fun requestFocus() {
        if (focused) return
        if (audio.requestAudioFocus(focus) != AudioManager.AUDIOFOCUS_REQUEST_GRANTED) {
            throw PluginFailure("FocusDenied")
        }
        val filter = IntentFilter(AudioManager.ACTION_AUDIO_BECOMING_NOISY)
        try {
            if (Build.VERSION.SDK_INT >= 33) context.registerReceiver(noisy, filter, Context.RECEIVER_NOT_EXPORTED)
            else context.registerReceiver(noisy, filter)
            focused = true
        } catch (e: Exception) {
            audio.abandonAudioFocusRequest(focus)
            throw e
        }
    }

    private fun abandonFocus() {
        if (!focused) return
        focused = false
        audio.abandonAudioFocusRequest(focus)
        context.unregisterReceiver(noisy)
    }

    private fun surround(): Set<String> {
        val codecs = linkedSetOf<String>()
        for (device in audio.getDevices(AudioManager.GET_DEVICES_OUTPUTS)) {
            if (device.type != AudioDeviceInfo.TYPE_HDMI && device.type != AudioDeviceInfo.TYPE_HDMI_ARC &&
                !(Build.VERSION.SDK_INT >= 31 && device.type == AudioDeviceInfo.TYPE_HDMI_EARC)) continue
            for (encoding in device.encodings) {
                when (encoding) {
                    AudioFormat.ENCODING_AC3 -> codecs.add("ac3")
                    AudioFormat.ENCODING_E_AC3, AudioFormat.ENCODING_E_AC3_JOC -> codecs.add("eac3")
                    AudioFormat.ENCODING_DTS -> codecs.add("dts")
                    AudioFormat.ENCODING_DTS_HD -> codecs.add("dts-hd")
                    AudioFormat.ENCODING_DOLBY_TRUEHD -> codecs.add("truehd")
                }
            }
        }
        return codecs
    }

    @android.annotation.TargetApi(29)
    private fun decoders(): Set<String> {
        val names = mapOf("video/avc" to "h264", "video/hevc" to "hevc",
            "video/x-vnd.on2.vp9" to "vp9", "video/av01" to "av1", "video/prores" to "prores")
        val supported = linkedSetOf<String>()
        for (codec in MediaCodecList(MediaCodecList.REGULAR_CODECS).codecInfos) {
            if (codec.isEncoder || !codec.isHardwareAccelerated || codec.isSoftwareOnly) continue
            for (type in codec.supportedTypes) names[type.lowercase()]?.let { supported.add(it) }
        }
        return supported
    }

    private fun pickDirectory(reply: PluginReply) {
        val read = Intent.FLAG_GRANT_READ_URI_PERMISSION
        val intent = Intent(Intent.ACTION_OPEN_DOCUMENT_TREE)
            .addFlags(read or Intent.FLAG_GRANT_PERSISTABLE_URI_PERMISSION or Intent.FLAG_GRANT_PREFIX_URI_PERMISSION)
        PluginHost.startForResult(intent) { result, data ->
            val uri = data?.data
            if (result != Activity.RESULT_OK || uri == null) {
                reply.failure(PluginFailure("Cancelled"))
            } else try {
                resolver.takePersistableUriPermission(uri, read)
                reply.success(uri.toString())
            } catch (e: Exception) {
                reply.failure(PluginFailure("Permission", e.toString()))
            }
        }
    }

    private fun document(method: String, args: JSONObject): Any {
        val tree = Uri.parse(args.getString("tree"))
        var file = DocumentFile.fromTreeUri(context, tree) ?: throw FileNotFoundException()
        for (part in args.getString("path").split('/')) {
            if (part.isEmpty()) continue
            require(part != "." && part != ".." && '\\' !in part)
            file = file.findFile(part) ?: throw FileNotFoundException(part)
        }
        fun metadata(doc: DocumentFile) = JSONObject().put("name", doc.name.orEmpty())
            .put("isDir", doc.isDirectory).put("size", doc.length()).put("modifiedMs", doc.lastModified())
        return when (method) {
            "listDocuments" -> {
                if (!file.isDirectory) throw FileNotFoundException()
                JSONArray().apply { for (child in file.listFiles()) put(metadata(child)) }
            }
            "statDocument" -> {
                if (!file.exists()) throw FileNotFoundException()
                metadata(file)
            }
            else -> {
                val uri = file.uri
                val fd = resolver.openFileDescriptor(uri, "r") ?: throw FileNotFoundException()
                fd.use { it.detachFd() } // Go owns the descriptor from here.
            }
        }
    }
}

private fun isTelevision(context: Context): Boolean {
    val modes = context.getSystemService(Context.UI_MODE_SERVICE) as UiModeManager
    return context.packageManager.hasSystemFeature(PackageManager.FEATURE_LEANBACK) ||
        modes.currentModeType == Configuration.UI_MODE_TYPE_TELEVISION
}

// Keep native spatial navigation and text editing on Android TV. Go receives
// the device identity for native keys and owns non-native button actions.
private class KeyCallback(private val original: Window.Callback, private val tv: Boolean) : Window.Callback by original {
    private val handler = Handler(Looper.getMainLooper())
    private var center: KeyEvent? = null
    private var held = false
    private val hold = Runnable {
        center?.let {
            held = true
            emit(it, longPress = true)
        }
    }

    private fun cancelCenter() {
        handler.removeCallbacks(hold)
        if (held) center?.let { emit(KeyEvent.changeAction(it, KeyEvent.ACTION_UP), longPress = true) }
        center = null
        held = false
    }

    private fun emit(event: KeyEvent, native: Boolean = false, longPress: Boolean = false) {
        val device = event.device
        val pad = device?.supportsSource(InputDevice.SOURCE_GAMEPAD) == true ||
            device?.supportsSource(InputDevice.SOURCE_JOYSTICK) == true
        PluginHost.emit(pluginID, "key", JSONObject().put("code", event.keyCode)
            .put("name", KeyEvent.keyCodeToString(event.keyCode))
            .put("down", event.action == KeyEvent.ACTION_DOWN).put("repeat", event.repeatCount)
            .put("native", native).put("longPress", longPress)
            .put("deviceName", if (pad) device?.name else "")
            .put("vendorId", if (pad) device?.vendorId else 0)
            .put("deviceId", event.deviceId).put("timeMs", event.eventTime))
    }

    override fun onWindowFocusChanged(hasFocus: Boolean) {
        if (!hasFocus) cancelCenter()
        original.onWindowFocusChanged(hasFocus)
    }

    override fun dispatchKeyEvent(event: KeyEvent): Boolean {
        if (event.action != KeyEvent.ACTION_DOWN && event.action != KeyEvent.ACTION_UP) {
            return original.dispatchKeyEvent(event)
        }
        val name = KeyEvent.keyCodeToString(event.keyCode)
        if (tv && event.keyCode == KeyEvent.KEYCODE_DPAD_CENTER) {
            // A held OK must never also click the underlying movie or first menu item.
            if (event.action == KeyEvent.ACTION_DOWN && event.repeatCount == 0) {
                cancelCenter()
                center = KeyEvent(event)
                emit(event, native = true)
                handler.postAtTime(hold, event.downTime + 500L)
            } else if (event.action == KeyEvent.ACTION_UP) {
                val down = center
                if (down != null && down.deviceId == event.deviceId) {
                    if (!held && !event.isCanceled) {
                        if (event.eventTime - down.downTime >= 500L) {
                            hold.run()
                        } else {
                            original.dispatchKeyEvent(down)
                            original.dispatchKeyEvent(event)
                        }
                    }
                    cancelCenter()
                }
            }
            return true
        }
        if (name.startsWith("KEYCODE_DPAD_")) {
            emit(event, native = true)
        } else if (name.startsWith("KEYCODE_MEDIA_") || name.startsWith("KEYCODE_BUTTON_") ||
            event.keyCode == KeyEvent.KEYCODE_CAPTIONS || event.keyCode == KeyEvent.KEYCODE_MENU ||
            event.keyCode == KeyEvent.KEYCODE_INFO) {
            emit(event)
            // Prevent Android from generating fallback DPAD_CENTER or BACK.
            if (tv && (event.keyCode == KeyEvent.KEYCODE_BUTTON_A || event.keyCode == KeyEvent.KEYCODE_BUTTON_B)) return true
        }
        return original.dispatchKeyEvent(event)
    }
}

private fun installKeys(activity: Activity) {
    val window = activity.window
    val callback = window.callback ?: return
    if (callback !is KeyCallback) window.callback = KeyCallback(callback, isTelevision(activity))
}

private class KeyForwarder : Application.ActivityLifecycleCallbacks {
    override fun onActivityResumed(activity: Activity) {
        if (activity === PluginHost.activity) installKeys(activity)
    }
    override fun onActivityCreated(a: Activity, state: Bundle?) {}
    override fun onActivityStarted(a: Activity) {}
    override fun onActivityPaused(a: Activity) {}
    override fun onActivityStopped(a: Activity) {}
    override fun onActivitySaveInstanceState(a: Activity, state: Bundle) {}
    override fun onActivityDestroyed(a: Activity) {}
}
