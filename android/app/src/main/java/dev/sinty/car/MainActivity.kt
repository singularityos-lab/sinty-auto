package dev.sinty.car

import android.Manifest
import android.app.Activity
import android.bluetooth.BluetoothAdapter
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.content.res.Configuration
import android.graphics.Typeface
import android.graphics.drawable.GradientDrawable
import android.os.Build
import android.os.Bundle
import android.util.Log
import android.util.TypedValue
import android.view.Gravity
import android.view.InputDevice
import android.view.KeyEvent
import android.view.MotionEvent
import android.view.SurfaceHolder
import android.view.SurfaceView
import android.view.View
import android.view.ViewGroup
import android.view.WindowManager
import android.widget.Button
import android.widget.FrameLayout
import android.widget.LinearLayout
import android.widget.ScrollView
import android.widget.Switch
import android.widget.TextView
import dev.sinty.car.core.car.Car
import dev.sinty.car.core.car.Host
import dev.sinty.car.core.car.Options
import dev.sinty.car.core.car.Receiver
import org.json.JSONArray
import java.net.Inet4Address
import java.net.NetworkInterface
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit

class MainActivity : Activity(), Host, SurfaceHolder.Callback {
    private val tag = "SintyCar"
    private val port = 5288
    private var videoWidth = 800
    private var videoHeight = 480

    private lateinit var receiver: Receiver
    private lateinit var video: Video
    private lateinit var sound: Sound
    private lateinit var usb: Usb
    private lateinit var wireless: Wireless

    private lateinit var root: FrameLayout
    private lateinit var screen: SurfaceView
    private lateinit var home: LinearLayout
    private lateinit var network: TextView
    private lateinit var overlay: FrameLayout

    @Volatile private var connected = false
    private var answer: CountDownLatch? = null
    @Volatile private var accepted = false

    private val prefs by lazy { getSharedPreferences("car", Context.MODE_PRIVATE) }

    private fun dp(v: Int): Int = TypedValue.applyDimension(TypedValue.COMPLEX_UNIT_DIP, v.toFloat(), resources.displayMetrics).toInt()

    private fun note(line: String) {
        Log.i(tag, line)
    }

    override fun onCreate(state: Bundle?) {
        super.onCreate(state)
        window.addFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON)
        val metrics = android.util.DisplayMetrics()
        @Suppress("DEPRECATION")
        windowManager.defaultDisplay.getRealMetrics(metrics)
        val wide = maxOf(metrics.widthPixels, metrics.heightPixels)
        val tall = minOf(metrics.widthPixels, metrics.heightPixels)
        when {
            wide >= 1920 && tall >= 1000 -> { videoWidth = 1920; videoHeight = 1080 }
            wide >= 1280 && tall >= 700 -> { videoWidth = 1280; videoHeight = 720 }
        }
        build()
        hideBars()

        val options = Options()
        options.width = videoWidth.toLong()
        options.height = videoHeight.toLong()
        options.density = maxOf(120, metrics.densityDpi * videoHeight / tall).toLong()
        options.stateDir = filesDir.absolutePath
        options.trustMode = prefs.getString("trust", Car.TrustOpen)
        options.rootsPEM = roots()
        options.make = Build.MANUFACTURER
        options.model = Build.MODEL
        receiver = Receiver(this, options)
        adoptDeviceCertificate()
        receiver.night(night())
        video = Video(videoWidth, videoHeight, ::note)
        sound = Sound(::note)
        usb = Usb(this, receiver, ::note)
        wireless = Wireless(this, receiver, port, ::note)
        screen.holder.addCallback(this)
        receiver.listen(port.toLong())
        usb.start()
        askPermissions()
        note("ready at ${videoWidth}x$videoHeight, trust ${options.trustMode}, Sinty roots ${receiver.hasSintyRoots()}")
    }

    private val provisioned = listOf("/vendor/etc/sinty-car", "/product/etc/sinty-car")

    private fun roots(): String {
        val text = StringBuilder()
        try {
            assets.open("roots.pem").use { text.append(it.readBytes().toString(Charsets.US_ASCII)) }
        } catch (_: Exception) {
        }
        for (dir in provisioned + filesDir.absolutePath) {
            val file = java.io.File(dir, "roots.pem")
            if (file.canRead()) text.append(file.readText())
        }
        return text.toString()
    }

    private fun adoptDeviceCertificate() {
        if (java.io.File(filesDir, "device/device.crt").exists()) return
        for (dir in provisioned) {
            val certificate = java.io.File(dir, "device.crt")
            val key = java.io.File(dir, "device.key")
            if (!certificate.canRead() || !key.canRead()) continue
            try {
                receiver.installDeviceCertificate(certificate.readText(), key.readText())
                note("device certificate adopted from $dir")
            } catch (e: Exception) {
                note("device certificate in $dir refused: ${e.message}")
            }
            return
        }
    }

    private fun night(): Boolean {
        if (prefs.contains("night")) return prefs.getBoolean("night", false)
        return resources.configuration.uiMode and Configuration.UI_MODE_NIGHT_MASK == Configuration.UI_MODE_NIGHT_YES
    }

    private fun hideBars() {
        @Suppress("DEPRECATION")
        window.decorView.systemUiVisibility = View.SYSTEM_UI_FLAG_FULLSCREEN or View.SYSTEM_UI_FLAG_HIDE_NAVIGATION or
            View.SYSTEM_UI_FLAG_IMMERSIVE_STICKY or View.SYSTEM_UI_FLAG_LAYOUT_STABLE or View.SYSTEM_UI_FLAG_LAYOUT_FULLSCREEN or View.SYSTEM_UI_FLAG_LAYOUT_HIDE_NAVIGATION
    }

    override fun onWindowFocusChanged(focus: Boolean) {
        super.onWindowFocusChanged(focus)
        if (focus) hideBars()
    }

    private fun askPermissions() {
        val wanted = mutableListOf(Manifest.permission.RECORD_AUDIO)
        if (Build.VERSION.SDK_INT >= 31) {
            wanted += Manifest.permission.BLUETOOTH_CONNECT
            wanted += Manifest.permission.BLUETOOTH_ADVERTISE
        }
        if (Build.VERSION.SDK_INT >= 33) wanted += Manifest.permission.NEARBY_WIFI_DEVICES else wanted += Manifest.permission.ACCESS_FINE_LOCATION
        val missing = wanted.filter { checkSelfPermission(it) != PackageManager.PERMISSION_GRANTED }
        if (missing.isEmpty()) wireless.start() else requestPermissions(missing.toTypedArray(), 1)
    }

    override fun onRequestPermissionsResult(code: Int, permissions: Array<out String>, results: IntArray) {
        super.onRequestPermissionsResult(code, permissions, results)
        if (Build.VERSION.SDK_INT < 31 || checkSelfPermission(Manifest.permission.BLUETOOTH_CONNECT) == PackageManager.PERMISSION_GRANTED) wireless.start()
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        usb.scan()
    }

    override fun onDestroy() {
        super.onDestroy()
        usb.stop()
        wireless.stop()
        receiver.stop()
        video.stop()
        sound.close()
    }

    private fun text(value: String, size: Float, color: Int, bold: Boolean = false): TextView = TextView(this).apply {
        text = value
        setTextSize(TypedValue.COMPLEX_UNIT_SP, size)
        setTextColor(getColor(color))
        if (bold) typeface = Typeface.create(Typeface.DEFAULT, Typeface.BOLD)
    }

    private fun shape(fill: Int, radius: Int, stroke: Boolean = true): GradientDrawable = GradientDrawable().apply {
        setColor(getColor(fill))
        cornerRadius = dp(radius).toFloat()
        if (stroke) setStroke(dp(1), getColor(R.color.border))
    }

    private fun button(label: Int, fill: Int, action: () -> Unit): Button = Button(this).apply {
        setText(label)
        isAllCaps = false
        setTextSize(TypedValue.COMPLEX_UNIT_SP, 16f)
        setTextColor(getColor(R.color.text))
        background = shape(fill, 8, fill != R.color.accent && fill != R.color.destructive)
        minHeight = dp(48)
        minimumHeight = dp(48)
        setPadding(dp(20), 0, dp(20), 0)
        stateListAnimator = null
        setOnClickListener { action() }
    }

    private fun spaced(view: View, top: Int = 0, start: Int = 0): View {
        view.layoutParams = LinearLayout.LayoutParams(ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT).apply {
            topMargin = dp(top)
            marginStart = dp(start)
        }
        return view
    }

    private fun build() {
        root = FrameLayout(this).apply { setBackgroundColor(getColor(R.color.window)) }
        screen = SurfaceView(this).apply { visibility = View.INVISIBLE }
        root.addView(screen, FrameLayout.LayoutParams(1, 1, Gravity.CENTER))
        home = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            gravity = Gravity.CENTER_HORIZONTAL
            setPadding(dp(32), dp(24), dp(32), dp(24))
        }
        home.addView(text(getString(R.string.waiting_title), 28f, R.color.text, true).apply { gravity = Gravity.CENTER })
        home.addView(spaced(text(getString(R.string.waiting_body), 16f, R.color.dim).apply { gravity = Gravity.CENTER; maxWidth = dp(520) }, 12))
        network = text("", 14f, R.color.dim).apply { gravity = Gravity.CENTER }
        home.addView(spaced(network, 12))
        val actions = LinearLayout(this).apply { orientation = LinearLayout.HORIZONTAL }
        actions.addView(button(R.string.make_visible, R.color.card) { visible() })
        actions.addView(spaced(button(R.string.settings, R.color.card) { settings() }, 0, 12))
        home.addView(spaced(actions, 24))
        root.addView(home, FrameLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT, Gravity.CENTER))
        overlay = FrameLayout(this).apply {
            setBackgroundColor(getColor(R.color.scrim))
            visibility = View.GONE
            isClickable = true
        }
        root.addView(overlay, FrameLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.MATCH_PARENT))
        setContentView(root)
        root.addOnLayoutChangeListener { _, l, t, r, b, _, _, _, _ -> fit(r - l, b - t) }
        screen.setOnTouchListener { _, e -> touch(e) }
        network.text = getString(R.string.waiting_network, addresses())
    }

    private fun addresses(): String {
        val out = ArrayList<String>()
        try {
            for (nic in NetworkInterface.getNetworkInterfaces()) {
                if (!nic.isUp || nic.isLoopback) continue
                for (a in nic.inetAddresses) if (a is Inet4Address) out.add("${a.hostAddress}:$port")
            }
        } catch (_: Exception) {
        }
        return out.joinToString(", ")
    }

    private fun fit(width: Int, height: Int) {
        if (width <= 0 || height <= 0) return
        var w = width
        var h = width * videoHeight / videoWidth
        if (h > height) {
            h = height
            w = height * videoWidth / videoHeight
        }
        val p = screen.layoutParams as FrameLayout.LayoutParams
        if (p.width != w || p.height != h) {
            p.width = w
            p.height = h
            screen.layoutParams = p
        }
    }

    private fun card(vararg children: View): LinearLayout = LinearLayout(this).apply {
        orientation = LinearLayout.VERTICAL
        background = shape(R.color.raised, 12)
        setPadding(dp(24), dp(24), dp(24), dp(24))
        children.forEach { addView(it) }
    }

    private fun show(content: View, width: Int = 420) {
        overlay.removeAllViews()
        overlay.addView(content, FrameLayout.LayoutParams(dp(width), ViewGroup.LayoutParams.WRAP_CONTENT, Gravity.CENTER))
        overlay.visibility = View.VISIBLE
    }

    private fun dismiss() {
        overlay.removeAllViews()
        overlay.visibility = View.GONE
        hideBars()
    }

    private fun visible() {
        try {
            startActivity(Intent(BluetoothAdapter.ACTION_REQUEST_DISCOVERABLE).putExtra(BluetoothAdapter.EXTRA_DISCOVERABLE_DURATION, 300))
        } catch (e: Exception) {
            note("cannot become visible: ${e.message}")
        }
    }

    private fun settings() {
        val list = LinearLayout(this).apply { orientation = LinearLayout.VERTICAL }
        list.addView(text(getString(R.string.settings), 22f, R.color.text, true))
        list.addView(spaced(text(getString(R.string.who_title), 14f, R.color.dim, true), 20))
        val mode = prefs.getString("trust", Car.TrustOpen)
        fun choice(title: Int, body: Int, value: String, enabled: Boolean) {
            val row = LinearLayout(this).apply {
                orientation = LinearLayout.VERTICAL
                background = shape(if (mode == value) R.color.accent else R.color.card, 8, mode != value)
                setPadding(dp(16), dp(12), dp(16), dp(12))
                alpha = if (enabled) 1f else 0.5f
                isClickable = enabled
                isFocusable = enabled
                contentDescription = getString(title)
                if (enabled) setOnClickListener {
                    prefs.edit().putString("trust", value).apply()
                    receiver.setTrustMode(value)
                    note("trust mode set to $value")
                    settings()
                }
            }
            row.addView(text(getString(title), 16f, R.color.text, true))
            row.addView(spaced(text(getString(if (enabled) body else R.string.who_official_missing), 14f, R.color.dim), 2))
            list.addView(row, LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT).apply { topMargin = dp(8) })
        }
        choice(R.string.who_open, R.string.who_open_body, Car.TrustOpen, true)
        choice(R.string.who_official, R.string.who_official_body, Car.TrustOfficial, receiver.hasSintyRoots())

        list.addView(spaced(text(getString(R.string.paired_title), 14f, R.color.dim, true), 20))
        val paired = JSONArray(receiver.paired())
        if (paired.length() == 0) list.addView(spaced(text(getString(R.string.paired_none), 16f, R.color.dim), 8))
        for (i in 0 until paired.length()) {
            val phone = paired.getJSONObject(i)
            val row = LinearLayout(this).apply {
                orientation = LinearLayout.HORIZONTAL
                gravity = Gravity.CENTER_VERTICAL
                background = shape(R.color.card, 8)
                setPadding(dp(16), dp(8), dp(8), dp(8))
            }
            val names = LinearLayout(this).apply { orientation = LinearLayout.VERTICAL }
            names.addView(text(phone.optString("name"), 16f, R.color.text, true))
            names.addView(text(phone.optString("fingerprint").take(16), 12f, R.color.dim))
            row.addView(names, LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f))
            row.addView(button(R.string.forget, R.color.destructive) {
                receiver.forget(phone.optString("fingerprint"))
                note("forgot phone ${phone.optString("name")}")
                settings()
            })
            list.addView(row, LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT).apply { topMargin = dp(8) })
        }

        val nightRow = LinearLayout(this).apply {
            orientation = LinearLayout.HORIZONTAL
            gravity = Gravity.CENTER_VERTICAL
        }
        val nightText = LinearLayout(this).apply { orientation = LinearLayout.VERTICAL }
        nightText.addView(text(getString(R.string.night), 16f, R.color.text, true))
        nightText.addView(text(getString(R.string.night_body), 14f, R.color.dim))
        nightRow.addView(nightText, LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f))
        nightRow.addView(Switch(this).apply {
            isChecked = night()
            contentDescription = getString(R.string.night)
            setOnCheckedChangeListener { _, on ->
                prefs.edit().putBoolean("night", on).apply()
                receiver.night(on)
            }
        })
        list.addView(nightRow, LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT).apply { topMargin = dp(20) })
        list.addView(spaced(button(R.string.done, R.color.accent) { dismiss() }, 24))

        val scroll = ScrollView(this).apply {
            background = shape(R.color.raised, 12)
            setPadding(dp(24), dp(24), dp(24), dp(24))
            addView(list)
        }
        overlay.removeAllViews()
        overlay.addView(scroll, FrameLayout.LayoutParams(dp(480), ViewGroup.LayoutParams.WRAP_CONTENT, Gravity.CENTER).apply {
            topMargin = dp(16)
            bottomMargin = dp(16)
        })
        overlay.visibility = View.VISIBLE
    }

    private fun touch(e: MotionEvent): Boolean {
        if (!connected || screen.width == 0) return true
        val action = when (e.actionMasked) {
            MotionEvent.ACTION_DOWN -> Car.TouchDown
            MotionEvent.ACTION_UP, MotionEvent.ACTION_CANCEL -> Car.TouchUp
            MotionEvent.ACTION_MOVE -> Car.TouchMove
            MotionEvent.ACTION_POINTER_DOWN -> Car.TouchPointerDown
            MotionEvent.ACTION_POINTER_UP -> Car.TouchPointerUp
            else -> return true
        }
        fun x(i: Int) = (e.getX(i) * videoWidth / screen.width).toLong().coerceIn(0, videoWidth - 1L)
        fun y(i: Int) = (e.getY(i) * videoHeight / screen.height).toLong().coerceIn(0, videoHeight - 1L)
        val count = minOf(e.pointerCount, 2)
        receiver.touch(action, e.actionIndex.coerceAtMost(1).toLong(), count.toLong(), x(0), y(0), if (count > 1) x(1) else 0, if (count > 1) y(1) else 0)
        return true
    }

    override fun dispatchKeyEvent(e: KeyEvent): Boolean {
        if (!connected || overlay.visibility == View.VISIBLE) return super.dispatchKeyEvent(e)
        val down = e.action == KeyEvent.ACTION_DOWN
        val turn = when (e.keyCode) {
            KeyEvent.KEYCODE_DPAD_LEFT, KeyEvent.KEYCODE_DPAD_UP -> -1L
            KeyEvent.KEYCODE_DPAD_RIGHT, KeyEvent.KEYCODE_DPAD_DOWN -> 1L
            else -> 0L
        }
        if (turn != 0L) {
            if (down) receiver.rotary(turn)
            return true
        }
        val code = when (e.keyCode) {
            KeyEvent.KEYCODE_DPAD_CENTER, KeyEvent.KEYCODE_ENTER, KeyEvent.KEYCODE_NUMPAD_ENTER -> Car.KeyEnter
            KeyEvent.KEYCODE_BACK, KeyEvent.KEYCODE_ESCAPE -> Car.KeyBack
            KeyEvent.KEYCODE_HOME -> Car.KeyHome
            KeyEvent.KEYCODE_SEARCH, KeyEvent.KEYCODE_VOICE_ASSIST -> Car.KeyVoice
            KeyEvent.KEYCODE_CALL -> Car.KeyCall
            KeyEvent.KEYCODE_ENDCALL -> Car.KeyEndCall
            KeyEvent.KEYCODE_MEDIA_PLAY_PAUSE, KeyEvent.KEYCODE_MEDIA_PLAY, KeyEvent.KEYCODE_MEDIA_PAUSE -> Car.KeyPlayPause
            KeyEvent.KEYCODE_MEDIA_NEXT -> Car.KeyNext
            KeyEvent.KEYCODE_MEDIA_PREVIOUS -> Car.KeyPrevious
            else -> return super.dispatchKeyEvent(e)
        }
        if (e.repeatCount == 0) receiver.key(code, down)
        return true
    }

    override fun onGenericMotionEvent(e: MotionEvent): Boolean {
        if (connected && e.action == MotionEvent.ACTION_SCROLL && e.isFromSource(InputDevice.SOURCE_CLASS_POINTER or InputDevice.SOURCE_ROTARY_ENCODER)) {
            val v = e.getAxisValue(MotionEvent.AXIS_SCROLL).let { if (it == 0f) e.getAxisValue(MotionEvent.AXIS_VSCROLL) else it }
            if (v != 0f) receiver.rotary(if (v > 0) 1 else -1)
            return true
        }
        return super.onGenericMotionEvent(e)
    }

    override fun surfaceCreated(holder: SurfaceHolder) {
        if (connected) video.attach(holder.surface)
    }

    override fun surfaceChanged(holder: SurfaceHolder, format: Int, width: Int, height: Int) {}

    override fun surfaceDestroyed(holder: SurfaceHolder) {
        video.attach(null)
    }

    override fun log(line: String) = note(line)

    override fun state(state: String, detail: String) {
        note("state $state $detail")
        runOnUiThread {
            when (state) {
                Car.StateConnected -> {
                    connected = true
                    dismiss()
                    home.visibility = View.GONE
                    screen.visibility = View.VISIBLE
                    if (screen.holder.surface?.isValid == true) video.attach(screen.holder.surface)
                }
                Car.StateRefused, Car.StateEnded -> {
                    val was = connected
                    connected = false
                    video.attach(null)
                    video.reset()
                    screen.visibility = View.INVISIBLE
                    home.visibility = View.VISIBLE
                    network.text = getString(R.string.waiting_network, addresses())
                    if (state == Car.StateRefused) refused(detail) else if (!was) dismiss()
                }
            }
        }
    }

    private fun refused(detail: String) {
        val reason = when {
            detail.startsWith("this device is not paired") -> R.string.refused_not_paired
            detail.startsWith("the certificate was not issued by Sinty") -> R.string.refused_not_sinty
            else -> R.string.refused_invalid
        }
        show(card(
            text(getString(R.string.refused_title), 22f, R.color.text, true),
            spaced(text(getString(reason), 16f, R.color.dim), 8),
            spaced(button(R.string.done, R.color.accent) { dismiss() }, 24),
        ))
    }

    override fun confirmPairing(code: String, name: String): Boolean {
        val latch = CountDownLatch(1)
        accepted = false
        answer = latch
        runOnUiThread {
            val buttons = LinearLayout(this).apply { orientation = LinearLayout.HORIZONTAL }
            buttons.addView(button(R.string.refuse, R.color.card) { accepted = false; latch.countDown() })
            buttons.addView(spaced(button(R.string.pair, R.color.accent) { accepted = true; latch.countDown() }, 0, 12))
            show(card(
                text(getString(R.string.pair_title, name), 22f, R.color.text, true),
                spaced(text(code.chunked(3).joinToString(" "), 56f, R.color.text, true).apply { letterSpacing = 0.08f; contentDescription = code }, 16),
                spaced(text(getString(R.string.pair_body), 16f, R.color.dim), 12),
                spaced(buttons, 24),
            ))
        }
        latch.await(2, TimeUnit.MINUTES)
        answer = null
        runOnUiThread { dismiss() }
        return accepted
    }

    override fun video(data: ByteArray) = video.push(data)

    override fun audio(stream: Long, pcm: ByteArray) = sound.play(stream.toInt(), pcm)

    override fun microphone(open: Boolean) {
        val allowed = checkSelfPermission(Manifest.permission.RECORD_AUDIO) == PackageManager.PERMISSION_GRANTED
        sound.microphone(open, allowed) { receiver.voice(it) }
    }
}
