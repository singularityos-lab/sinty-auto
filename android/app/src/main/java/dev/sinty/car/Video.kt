package dev.sinty.car

import android.media.MediaCodec
import android.media.MediaFormat
import android.os.Build
import android.view.Surface
import java.util.concurrent.LinkedBlockingQueue
import java.util.concurrent.TimeUnit

class Video(private val width: Int, private val height: Int, private val log: (String) -> Unit) {
    private val queue = LinkedBlockingQueue<ByteArray>(240)
    private var worker: Thread? = null
    private var config: ByteArray? = null
    @Volatile private var surface: Surface? = null
    @Volatile private var running = false
    @Volatile var frames = 0L
        private set

    fun push(data: ByteArray) {
        if (isConfig(data)) config = data
        if (!queue.offer(data)) {
            queue.clear()
            config?.let { queue.offer(it) }
        }
    }

    fun attach(target: Surface?) {
        if (target != null && target === surface && running) return
        stop()
        surface = target
        if (target == null) return
        queue.clear()
        config?.let { queue.offer(it) }
        running = true
        worker = Thread({ decode(target) }, "video").also { it.start() }
    }

    fun stop() {
        running = false
        worker?.join(1000)
        worker = null
    }

    fun reset() {
        config = null
        queue.clear()
        frames = 0
    }

    private fun nalType(data: ByteArray): Int {
        var i = 0
        while (i + 3 < data.size && i < 8) {
            if (data[i].toInt() == 0 && data[i + 1].toInt() == 0 && data[i + 2].toInt() == 1) return data[i + 3].toInt() and 0x1f
            i++
        }
        return -1
    }

    private fun isConfig(data: ByteArray): Boolean = nalType(data).let { it == 7 || it == 8 }

    private fun decode(target: Surface) {
        var codec: MediaCodec? = null
        try {
            val format = MediaFormat.createVideoFormat(MediaFormat.MIMETYPE_VIDEO_AVC, width, height)
            if (Build.VERSION.SDK_INT >= 30) format.setInteger(MediaFormat.KEY_LOW_LATENCY, 1)
            codec = MediaCodec.createDecoderByType(MediaFormat.MIMETYPE_VIDEO_AVC)
            codec.configure(format, target, null, 0)
            codec.start()
            log("video decoder ${codec.name} at ${width}x$height")
            val info = MediaCodec.BufferInfo()
            var started = false
            while (running) {
                val data = queue.poll(10, TimeUnit.MILLISECONDS)
                if (data != null) {
                    val configuration = isConfig(data)
                    if (!started && !configuration && nalType(data) != 5) continue
                    var index = -1
                    while (running && index < 0) index = codec.dequeueInputBuffer(10000)
                    if (index < 0) break
                    val buffer = codec.getInputBuffer(index) ?: continue
                    buffer.clear()
                    buffer.put(data, 0, minOf(data.size, buffer.capacity()))
                    val flags = if (configuration && nalType(data) == 7 && !hasFrame(data)) MediaCodec.BUFFER_FLAG_CODEC_CONFIG else 0
                    codec.queueInputBuffer(index, 0, minOf(data.size, buffer.capacity()), System.nanoTime() / 1000, flags)
                    started = true
                }
                while (true) {
                    val out = codec.dequeueOutputBuffer(info, 0)
                    if (out < 0) break
                    codec.releaseOutputBuffer(out, true)
                    frames++
                    if (frames == 1L || frames % 150 == 0L) log("video frames shown: $frames")
                }
            }
        } catch (e: Exception) {
            log("video decoder failed: $e")
        } finally {
            try {
                codec?.stop()
            } catch (_: Exception) {
            }
            codec?.release()
        }
    }

    private fun hasFrame(data: ByteArray): Boolean {
        var i = 0
        while (i + 3 < data.size) {
            if (data[i].toInt() == 0 && data[i + 1].toInt() == 0 && data[i + 2].toInt() == 1) {
                val t = data[i + 3].toInt() and 0x1f
                if (t == 1 || t == 5) return true
                i += 3
            } else {
                i++
            }
        }
        return false
    }
}
