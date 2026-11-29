package dev.sinty.car

import android.app.PendingIntent
import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.content.IntentFilter
import android.hardware.usb.UsbConstants
import android.hardware.usb.UsbDevice
import android.hardware.usb.UsbManager
import android.os.Build
import dev.sinty.car.core.car.Receiver

class Usb(private val context: Context, private val receiver: Receiver, private val log: (String) -> Unit) {
    private val manager = context.getSystemService(Context.USB_SERVICE) as UsbManager?
    private val permission = "dev.sinty.car.USB_PERMISSION"
    private val busy = HashSet<String>()

    private val events = object : BroadcastReceiver() {
        override fun onReceive(c: Context, intent: Intent) {
            val device: UsbDevice? = if (Build.VERSION.SDK_INT >= 33) intent.getParcelableExtra(UsbManager.EXTRA_DEVICE, UsbDevice::class.java)
            else @Suppress("DEPRECATION") intent.getParcelableExtra(UsbManager.EXTRA_DEVICE)
            when (intent.action) {
                UsbManager.ACTION_USB_DEVICE_ATTACHED -> device?.let { consider(it) }
                permission -> if (device != null && intent.getBooleanExtra(UsbManager.EXTRA_PERMISSION_GRANTED, false)) open(device)
                else log("USB access was not granted")
            }
        }
    }

    fun start() {
        if (manager == null) {
            log("this device has no USB host support")
            return
        }
        val filter = IntentFilter(UsbManager.ACTION_USB_DEVICE_ATTACHED).apply { addAction(permission) }
        if (Build.VERSION.SDK_INT >= 33) context.registerReceiver(events, filter, Context.RECEIVER_NOT_EXPORTED)
        else context.registerReceiver(events, filter)
        scan()
    }

    fun scan() {
        manager?.deviceList?.values?.forEach { consider(it) }
    }

    fun stop() {
        if (manager != null) context.unregisterReceiver(events)
    }

    fun consider(device: UsbDevice) {
        val m = manager ?: return
        if (device.deviceClass == UsbConstants.USB_CLASS_HUB) return
        if (m.hasPermission(device)) {
            open(device)
            return
        }
        val flags = if (Build.VERSION.SDK_INT >= 31) PendingIntent.FLAG_MUTABLE else 0
        val intent = Intent(permission).setPackage(context.packageName)
        m.requestPermission(device, PendingIntent.getBroadcast(context, 0, intent, flags))
    }

    private fun open(device: UsbDevice) {
        val m = manager ?: return
        synchronized(busy) {
            if (!busy.add(device.deviceName)) return
        }
        Thread({
            val connection = m.openDevice(device)
            try {
                if (connection == null) {
                    log("USB device ${device.deviceName} cannot be opened")
                } else {
                    log("USB device %04x:%04x at %s".format(device.vendorId, device.productId, device.deviceName))
                    val switched = receiver.serveUSB(connection.fileDescriptor.toLong(), connection.rawDescriptors)
                    if (switched) log("waiting for the phone to come back in accessory mode")
                }
            } catch (e: Exception) {
                log("USB session ended: ${e.message}")
            } finally {
                connection?.close()
                synchronized(busy) { busy.remove(device.deviceName) }
            }
        }, "usb").start()
    }
}
