package dev.mygo

import android.app.Activity
import android.app.PictureInPictureParams
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.content.res.Configuration
import android.os.Build
import android.os.Bundle
import android.util.Rational
import android.view.Surface
import android.view.SurfaceHolder
import android.view.ViewGroup
import android.widget.FrameLayout
import androidx.annotation.Keep
import org.json.JSONObject
import kotlin.math.roundToInt

@Keep
internal class MPVSurfaceView(context: Context, private val token: Long) : VideoPlaneLayout(context), SurfaceHolder.Callback {
    // Native.view() looks up this handle when ui.NativeView embeds a view.
    private val viewHandle = Native.retain(this)
    private var wid = 0L
    private var mounted = false
    private var pendingBounds: FrameLayout.LayoutParams? = null
    private var fps = 0f
    var pip: BeePlayerPiPActivity? = null
    var disposed = false
        private set

    // Implemented in bridge_android.go, linked into libmygoapp.so. All calls
    // run synchronously on the holder thread. Event numbers match SurfaceKind.
    private external fun nativeSurface(token: Long, event: Int, handle: Long, surface: Surface?, w: Int, h: Int): Long

    init {
        nativeSurface(token, 0, viewHandle, null, 0, 0)
        holder.addCallback(this)
    }

    override fun surfaceCreated(holder: SurfaceHolder) {
        if (disposed) return
        val frame = holder.surfaceFrame
        wid = nativeSurface(token, 1, 0, holder.surface, frame.width(), frame.height())
        if (fps > 0f) runCatching { frameRate(fps) }
    }

    override fun surfaceChanged(holder: SurfaceHolder, format: Int, width: Int, height: Int) {
        if (wid != 0L) nativeSurface(token, 2, wid, null, width, height)
    }

    override fun surfaceDestroyed(holder: SurfaceHolder) {
        // Do not post this or use PluginHost.emit. Go detaches mpv before
        // deleting the global Surface reference and returning to Android.
        if (wid != 0L) wid = nativeSurface(token, 3, wid, null, 0, 0)
    }

    // This holder borrows a separate JNI reference. Its destruction must
    // unbind the plane synchronously, even if the video holder is still live.
    private val osdEvents = object : SurfaceHolder.Callback {
        private var handle = 0L
        override fun surfaceCreated(holder: SurfaceHolder) {
            if (disposed) return
            val frame = holder.surfaceFrame
            handle = nativeSurface(token, 8, 0, holder.surface, frame.width(), frame.height())
        }
        override fun surfaceChanged(holder: SurfaceHolder, format: Int, width: Int, height: Int) {
            if (handle != 0L) nativeSurface(token, 9, handle, null, width, height)
        }
        override fun surfaceDestroyed(holder: SurfaceHolder) {
            if (handle != 0L) handle = nativeSurface(token, 10, handle, null, 0, 0)
        }
    }

    fun plane(width: Int, height: Int) = setVideoPlane(width, height, osdEvents)

    fun frameRate(rate: Float) {
        if (Build.VERSION.SDK_INT < 30) throw PluginFailure("Unsupported")
        fps = rate
        if (holder.surface.isValid) {
            holder.surface.setFrameRate(rate, Surface.FRAME_RATE_COMPATIBILITY_FIXED_SOURCE)
        }
    }

    // For the manual-hole path move out of MyGo's hidden clip and into
    // the same SurfaceWindow box, below its translucent UI surface.
    fun place(args: JSONObject) {
        if (disposed) return
        val density = resources.displayMetrics.density
        fun px(name: String) = (args.getDouble(name) * density).roundToInt()
        val bounds = FrameLayout.LayoutParams(px("width"), px("height")).apply {
            leftMargin = px("x")
            topMargin = px("y")
        }
        if (pip != null) {
            pendingBounds = bounds
        } else if (!mounted) {
            val clip = parent as ViewGroup
            val box = clip.parent as FrameLayout
            clip.removeView(this)
            box.addView(this, 0, bounds)
            mounted = true
        } else layoutParams = bounds
    }

    fun returnFromPiP(parent: ViewGroup, bounds: ViewGroup.LayoutParams) {
        pip = null
        if (!disposed) parent.addView(this, 0, pendingBounds ?: bounds)
        pendingBounds = null
    }

    fun dispose() {
        disposed = true
        plane(0, 0)
        pip?.finish()
        (parent as? ViewGroup)?.removeView(this)
        surfaceDestroyed(holder)
        holder.removeCallback(this)
        Native.objects.remove(viewHandle)
    }
}

// MyGo beta.15's generated MyGoActivity does not declare PiP support.
// The plugin manifest can add an activity, but cannot patch that attribute.
// Lend this video surface to a PiP-only host and return it on expansion.
class BeePlayerPiPActivity : Activity() {
    private var video: MPVSurfaceView? = null
    private var previous: ViewGroup? = null
    private var bounds: ViewGroup.LayoutParams? = null
    private var entered = false

    companion object {
        private data class Request(val view: MPVSurfaceView, val ratio: Rational, val reply: PluginReply)
        private var pending: Request? = null

        internal fun start(activity: Activity, view: MPVSurfaceView, width: Int, height: Int, reply: PluginReply) {
            if (!activity.packageManager.hasSystemFeature(PackageManager.FEATURE_PICTURE_IN_PICTURE)) {
                throw PluginFailure("Unsupported")
            }
            if (pending != null || view.pip != null) throw PluginFailure("Busy")
            // Android restricts the regular PiP aspect ratio to [1/2.39, 2.39].
            val ratio = Rational(width, height).coerceIn(Rational(100, 239), Rational(239, 100))
            pending = Request(view, ratio, reply)
            try {
                activity.startActivity(Intent(activity, BeePlayerPiPActivity::class.java))
            } catch (e: Exception) {
                pending = null
                throw e
            }
        }
    }

    override fun onCreate(state: Bundle?) {
        super.onCreate(state)
        val request = pending
        pending = null
        if (request == null) return finish()
        val view = request.view
        val parent = view.parent as? ViewGroup
        if (view.disposed || parent == null) {
            request.reply.failure(PluginFailure("NoView"))
            return finish()
        }
        video = view
        previous = parent
        bounds = view.layoutParams
        view.pip = this
        parent.removeView(view)
        setContentView(view, ViewGroup.LayoutParams(-1, -1))
        window.decorView.post {
            val params = PictureInPictureParams.Builder().setAspectRatio(request.ratio).build()
            entered = runCatching { !isFinishing && enterPictureInPictureMode(params) }.getOrDefault(false)
            if (entered) request.reply.success(null)
            else {
                request.reply.failure(PluginFailure("Unsupported", "PiP was declined"))
                finish()
            }
        }
    }

    override fun onPictureInPictureModeChanged(inPip: Boolean, config: Configuration) {
        super.onPictureInPictureModeChanged(inPip, config)
        if (entered && !inPip) finish()
    }

    override fun onStop() {
        super.onStop()
        if (entered) finish()
    }

    override fun onDestroy() {
        video?.let { view ->
            (view.parent as? ViewGroup)?.removeView(view)
            view.returnFromPiP(checkNotNull(previous), checkNotNull(bounds))
        }
        super.onDestroy()
    }
}
