package dev.sinty.car

import android.annotation.SuppressLint
import android.media.AudioAttributes
import android.media.AudioFormat
import android.media.AudioRecord
import android.media.AudioTrack
import android.media.MediaRecorder
import dev.sinty.car.core.car.Car
import java.util.concurrent.LinkedBlockingQueue
import java.util.concurrent.TimeUnit

class Sound(private val log: (String) -> Unit) {
    private class Output(val rate: Int, val channels: Int, val usage: Int) {
        val queue = LinkedBlockingQueue<ByteArray>(200)
        var thread: Thread? = null
        @Volatile var bytes = 0L
    }

    private val outputs = mapOf(
        Car.StreamMedia.toInt() to Output(48000, 2, AudioAttributes.USAGE_MEDIA),
        Car.StreamGuidance.toInt() to Output(16000, 1, AudioAttributes.USAGE_ASSISTANCE_NAVIGATION_GUIDANCE),
        Car.StreamSystem.toInt() to Output(16000, 1, AudioAttributes.USAGE_ASSISTANCE_SONIFICATION),
    )
    @Volatile private var running = true
    @Volatile private var recording = false
    private var recorder: Thread? = null

    fun play(stream: Int, pcm: ByteArray) {
        val out = outputs[stream] ?: return
        if (out.thread == null) {
            synchronized(out) {
                if (out.thread == null) out.thread = Thread({ drain(stream, out) }, "audio-$stream").also { it.start() }
            }
        }
        if (!out.queue.offer(pcm)) out.queue.clear()
    }

    private fun drain(stream: Int, out: Output) {
        val mask = if (out.channels == 2) AudioFormat.CHANNEL_OUT_STEREO else AudioFormat.CHANNEL_OUT_MONO
        val size = maxOf(AudioTrack.getMinBufferSize(out.rate, mask, AudioFormat.ENCODING_PCM_16BIT), out.rate * out.channels * 2 / 5)
        val track = AudioTrack.Builder()
            .setAudioAttributes(AudioAttributes.Builder().setUsage(out.usage).build())
            .setAudioFormat(AudioFormat.Builder().setSampleRate(out.rate).setChannelMask(mask).setEncoding(AudioFormat.ENCODING_PCM_16BIT).build())
            .setBufferSizeInBytes(size)
            .setTransferMode(AudioTrack.MODE_STREAM)
            .build()
        track.play()
        log("audio stream $stream plays at ${out.rate} Hz, ${out.channels} channels")
        try {
            while (running) {
                val pcm = out.queue.poll(200, TimeUnit.MILLISECONDS) ?: continue
                track.write(pcm, 0, pcm.size)
                val before = out.bytes
                out.bytes += pcm.size
                if (before / 960000 != out.bytes / 960000) log("audio stream $stream played ${out.bytes} bytes")
            }
        } finally {
            track.release()
        }
    }

    @SuppressLint("MissingPermission")
    fun microphone(open: Boolean, allowed: Boolean, sink: (ByteArray) -> Unit) {
        recording = open
        if (!open || recorder?.isAlive == true) return
        if (!allowed) {
            log("the phone opened the microphone but the permission is missing")
            return
        }
        recorder = Thread({
            val rate = 16000
            val size = maxOf(AudioRecord.getMinBufferSize(rate, AudioFormat.CHANNEL_IN_MONO, AudioFormat.ENCODING_PCM_16BIT), 3200)
            var record: AudioRecord? = null
            try {
                record = AudioRecord(MediaRecorder.AudioSource.VOICE_RECOGNITION, rate, AudioFormat.CHANNEL_IN_MONO, AudioFormat.ENCODING_PCM_16BIT, size)
                record.startRecording()
                log("microphone open")
                val frame = ByteArray(640)
                var sent = 0L
                while (running && recording) {
                    val n = record.read(frame, 0, frame.size)
                    if (n <= 0) break
                    sink(if (n == frame.size) frame.clone() else frame.copyOf(n))
                    sent += n
                }
                log("microphone closed after $sent bytes")
            } catch (e: Exception) {
                log("microphone failed: $e")
            } finally {
                record?.release()
            }
        }, "microphone").also { it.start() }
    }

    fun close() {
        running = false
        recording = false
    }
}
