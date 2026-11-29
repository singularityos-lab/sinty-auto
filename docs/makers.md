# Sinty Car for radio and phone makers

Sinty Car projects a Sinty phone onto a head unit, over USB or wirelessly.
This page is for makers who ship it in the official mode, where a phone and
a radio trust each other through certificates issued under the Sinty Car
root, with no pairing step for the driver.

## Trust chain

```
Sinty Car Root            kept offline by Sinty
└── maker authority       one per maker, cannot issue further authorities
    └── device            one per radio or phone, key never leaves the device
```

A radio accepts a phone when the phone presents a device certificate and the
maker authority that issued it, and the chain ends at a root the radio
carries. The phone checks the radio the same way.

## Becoming a maker

1. Create the key of your authority on a machine you control and keep it
   there:

   ```
   sinty-auto-pki request -out maker -name "Your Company"
   ```

   This writes `maker/device.key` and `maker/device.csr`.
2. Send `device.csr` to your Sinty partner contact with your company name
   and the products it covers.
3. Sinty returns `ca.crt`, your maker authority, valid for five years. Store
   it next to the key as `maker/ca.crt` and rename the key to `maker/ca.key`.

## One certificate per device

On each device, or on the provisioning station of your line:

```
sinty-auto-pki request -out unit -name "Model 42 radio"
sinty-auto-pki issue -ca maker -csr unit/device.csr -out unit/device.crt
cat maker/ca.crt >> unit/device.crt
```

`device.crt` now holds the device certificate followed by your authority.
Device certificates are valid for 825 days unless you pass `-days`.

## Where the files go

| Device | Certificate and key | Sinty root |
| --- | --- | --- |
| Radio running the Sinty Car app | `device.crt` and `device.key` in `/vendor/etc/sinty-car/` or `/product/etc/sinty-car/` | `roots.pem` in the same directory, or built into the app |
| Sinty phone | `/etc/sinty-auto/device.crt` and `/etc/sinty-auto/device.key` | `/usr/share/sinty-auto/roots.pem` |

The radio reads the files at start and keeps a private copy. The key file
must be readable by the app only.

## Modes on the radio

Settings, Who can connect:

- **Sinty certified phones only**: the official mode. A phone outside the
  chain is refused.
- **Phones paired with a code**: any Sinty phone connects after the driver
  confirms a six digit code shown on both screens. The radio remembers the
  phone and Settings lists it with a Forget button.

A phone inside the chain connects in both modes without pairing.

## When a phone is refused

The radio tells the phone why, and both show it:

| Status | Shown as | Cause |
| --- | --- | --- |
| 1 | this device is not paired with the other one | open mode, the code was not confirmed or the pairing was forgotten |
| 2 | the certificate was not issued by Sinty | official mode, the chain does not end at a Sinty root |
| 3 | the certificate is not valid | expired, not yet valid or unreadable |

## Building the receiver

The receiver is the Go head unit core of this repository behind a thin
Android shell:

```
android/build-core.sh
cd android && gradle assembleRelease
```

To sign a release, set `SINTY_CAR_KEYSTORE`, `SINTY_CAR_KEYSTORE_PASSWORD`,
`SINTY_CAR_KEY_PASSWORD` and optionally `SINTY_CAR_KEY_ALIAS`.

The app needs Android 8 or later, a hardware H.264 decoder and, for the
connection without a cable, Bluetooth and a Wi-Fi hotspot.
