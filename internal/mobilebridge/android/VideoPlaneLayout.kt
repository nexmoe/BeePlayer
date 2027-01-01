package dev.mygo

import android.content.Context
import android.graphics.PixelFormat
import android.view.Gravity
import android.view.SurfaceHolder
import android.view.SurfaceView
import android.widget.FrameLayout
import kotlin.math.roundToInt

// A normal GPU session owns just one full-size surface. A verified
// MediaCodec VO also needs a transparent, full-viewport subtitle surface.
// The MyGo control layer stays above both media surfaces.
internal open class VideoPlaneLayout(context: Context) : FrameLayout(context) {
    private val video = SurfaceView(context)
    val holder: SurfaceHolder get() = video.holder
    private var overlay: SurfaceView? = null
    private var aspect = 0.0

    init { addView(video, LayoutParams(-1, -1)) }

    fun setVideoPlane(w: Int, h: Int, events: SurfaceHolder.Callback) {
        aspect = if (w > 0 && h > 0) w.toDouble() / h else 0.0
        if (aspect == 0.0) {
            overlay?.let { view ->
                removeView(view)
                events.surfaceDestroyed(view.holder)
                view.holder.removeCallback(events)
            }
            overlay = null
        } else if (overlay == null) {
            overlay = SurfaceView(context).apply {
                setZOrderMediaOverlay(true)
                holder.setFormat(PixelFormat.TRANSLUCENT)
                holder.addCallback(events)
                this@VideoPlaneLayout.addView(this, LayoutParams(-1, -1))
            }
        }
        fit(width, height)
    }

    override fun onSizeChanged(w: Int, h: Int, oldw: Int, oldh: Int) {
        super.onSizeChanged(w, h, oldw, oldh)
        fit(w, h)
    }

    private fun fit(w: Int, h: Int) {
        if (aspect <= 0.0 || w <= 0 || h <= 0) {
            video.layoutParams = LayoutParams(-1, -1)
            return
        }
        val vw = (h * aspect).roundToInt().coerceIn(1, w)
        val vh = (w / aspect).roundToInt().coerceIn(1, h)
        video.layoutParams = LayoutParams(vw, vh, Gravity.CENTER)
    }
}
