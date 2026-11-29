package dev.sinty.car

import android.annotation.SuppressLint
import android.bluetooth.BluetoothManager
import android.bluetooth.BluetoothServerSocket
import android.bluetooth.BluetoothSocket
import android.content.Context
import android.net.wifi.WifiManager
import android.os.Build
import android.os.Handler
import android.os.Looper
import dev.sinty.car.core.car.Car
import dev.sinty.car.core.car.Receiver
import dev.sinty.car.core.car.Stream
import java.net.Inet4Address
import java.net.NetworkInterface
import java.util.UUID
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit

class Wireless(private val context: Context, private val receiver: Receiver, private val port: Int, private val log: (String) -> Unit) {
    private class Network(val ssid: String, val key: String, val bssid: String, val address: String)

    private var server: BluetoothServerSocket? = null
    private var reservation: WifiManager.LocalOnlyHotspotReservation? = null
    @Volatile private var running = false

    private class Link(private val socket: BluetoothSocket) : Stream {
        private val input = socket.inputStream
        private val output = socket.outputStream
        override fun read(max: Long): ByteArray {
            val buffer = ByteArray(max.toInt().coerceIn(1, 4096))
            val n = input.read(buffer)
            if (n < 0) throw java.io.EOFException()
            return if (n == buffer.size) buffer else buffer.copyOf(n)
        }

        override fun write(data: ByteArray) {
            output.write(data)
            output.flush()
        }

        override fun close() {
            try {
                socket.close()
            } catch (_: Exception) {
            }
        }
    }

    @SuppressLint("MissingPermission")
    fun start() {
        if (running) return
        val adapter = (context.getSystemService(Context.BLUETOOTH_SERVICE) as BluetoothManager?)?.adapter
        if (adapter == null || !adapter.isEnabled) {
            log("Bluetooth is off or missing, wireless start is unavailable")
            return
        }
        running = true
        Thread({
            try {
                val listening = adapter.listenUsingRfcommWithServiceRecord("Sinty Car", UUID.fromString(Car.serviceUUID()))
                server = listening
                log("waiting for a paired phone over Bluetooth")
                while (running) {
                    val socket = listening.accept()
                    log("phone ${socket.remoteDevice.address} opened the wireless channel")
                    Thread({ serve(socket) }, "wireless-offer").start()
                }
            } catch (e: Exception) {
                if (running) log("Bluetooth listener stopped: ${e.message}")
            }
        }, "wireless").start()
    }

    fun stop() {
        running = false
        try {
            server?.close()
        } catch (_: Exception) {
        }
        reservation?.close()
        reservation = null
    }

    private fun serve(socket: BluetoothSocket) {
        val network = hotspot() ?: current()
        if (network == null) {
            log("no network to offer to the phone")
            socket.close()
            return
        }
        log("offering network ${network.ssid} at ${network.address}:$port")
        receiver.offer(Link(socket), network.ssid, network.key, network.bssid, network.address, port.toLong())
    }

    private fun addresses(): List<Pair<String, String>> {
        val out = ArrayList<Pair<String, String>>()
        for (nic in NetworkInterface.getNetworkInterfaces()) {
            if (!nic.isUp || nic.isLoopback) continue
            for (a in nic.inetAddresses) {
                if (a is Inet4Address && a.isSiteLocalAddress) out.add(nic.name to (a.hostAddress ?: continue))
            }
        }
        return out
    }

    @SuppressLint("MissingPermission")
    private fun hotspot(): Network? {
        val wifi = context.applicationContext.getSystemService(Context.WIFI_SERVICE) as WifiManager? ?: return null
        val before = addresses().map { it.second }.toSet()
        var held = reservation
        if (held == null) {
            val ready = CountDownLatch(1)
            try {
                wifi.startLocalOnlyHotspot(object : WifiManager.LocalOnlyHotspotCallback() {
                    override fun onStarted(r: WifiManager.LocalOnlyHotspotReservation) {
                        held = r
                        ready.countDown()
                    }

                    override fun onFailed(reason: Int) {
                        log("the hotspot did not start, reason $reason")
                        ready.countDown()
                    }
                }, Handler(Looper.getMainLooper()))
            } catch (e: Exception) {
                log("the hotspot is not available: ${e.message}")
                return null
            }
            ready.await(15, TimeUnit.SECONDS)
            reservation = held
        }
        val r = held ?: return null
        var ssid = ""
        var key = ""
        var bssid = ""
        if (Build.VERSION.SDK_INT >= 30) {
            val c = r.softApConfiguration
            ssid = (if (Build.VERSION.SDK_INT >= 33) c.wifiSsid?.toString()?.trim('"') else @Suppress("DEPRECATION") c.ssid) ?: ""
            key = c.passphrase ?: ""
            bssid = c.bssid?.toString() ?: ""
        } else {
            @Suppress("DEPRECATION") val c = r.wifiConfiguration
            if (c != null) {
                @Suppress("DEPRECATION")
                ssid = c.SSID ?: ""
                @Suppress("DEPRECATION")
                key = c.preSharedKey ?: ""
            }
        }
        var address = ""
        for (i in 0 until 20) {
            address = addresses().map { it.second }.firstOrNull { it !in before } ?: addresses().map { it.second }.firstOrNull { it.endsWith(".1") } ?: ""
            if (address != "") break
            Thread.sleep(250)
        }
        if (ssid == "" || address == "") return null
        return Network(ssid, key, bssid, address)
    }

    @SuppressLint("MissingPermission")
    private fun current(): Network? {
        val wifi = context.applicationContext.getSystemService(Context.WIFI_SERVICE) as WifiManager? ?: return null
        @Suppress("DEPRECATION") val info = wifi.connectionInfo ?: return null
        val address = addresses().firstOrNull()?.second ?: return null
        @Suppress("DEPRECATION")
        return Network(info.ssid?.trim('"') ?: "", "", info.bssid ?: "", address)
    }
}
