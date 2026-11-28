# sinty-auto

Android Auto for Sinty OS, on the phone side. A Sinty phone projects a car
session to a head unit over USB or wirelessly: the car screen is a compositor
output rendered by the Singularity shell, encoded as H.264 and streamed to the
car, while touches, keys, sensors and the car microphone come back.

## Components

| Binary | Runs as | Role |
| --- | --- | --- |
| `sinty-auto` | session user | Protocol session, projection output, audio and microphone routing, navigation, media and call status for the car cluster, `dev.sinty.Auto1` status on the session bus |
| `sinty-auto-usb` | root | USB gadget in Android Open Accessory mode through configfs and FunctionFS; hands the accessory link to the session over `/run/sinty-auto/usb.sock` |
| `sinty-auto-hu` | anyone | Head unit for testing: connects over TCP, USB host or Bluetooth plus Wi-Fi, records the received video, audio and cluster data |

`sinty-auto` drives:

- `zsingularity_projection_manager_v1` (labwc) through the shell's
  `dev.sinty.Projection1` service, for the car output and its touch and keys
- `sinty-cast` and `sinty-cast-audio` from
  [sinty-media](https://github.com/singularityos-lab/sinty-media) for capture,
  encoding and the PipeWire endpoints
- BlueZ and the NetworkManager D-Bus API (served by
  [sinty-nm](https://github.com/singularityos-lab/sinty-nm)) for wireless sessions

## Transports

- **USB**: the head unit sends the AOA requests, `sinty-auto-usb` re-enumerates
  as `18d1:2d00` and bridges the two bulk endpoints.
- **Wireless**: once the head unit is paired and connected over Bluetooth, the
  phone reads its RFCOMM channel through SDP, receives the access point
  credentials, joins it and opens TCP to the address the head unit announced
  (port 5288 by default).
- **TCP**: `sinty-auto -listen addr:port`, for development.

## Certificates

The phone identity is a self-signed certificate created on first run under
`$XDG_STATE_HOME/sinty-auto`. Head units that only trust phones certified by
Google refuse it during the TLS handshake; `sinty-auto` logs that refusal as
`head unit refused the phone certificate`. Head units and test tools that
accept any phone certificate work end to end.

## Build

    CGO_ENABLED=0 go build -trimpath -o bin/ ./cmd/...

The USB gadget needs `CONFIG_USB_CONFIGFS_F_FS` and a USB device controller.

## Test

    go test ./...

`internal/headunit` runs a full session between the phone and the test head
unit over loopback TCP.

## Use of Generative AI

Maintainers may use generative AI tools as assistants while working on
sinty-auto. Non-trivial assisted commits disclose the tool, model, and scope of
the work.

Use these trailers for non-trivial assisted commits:

```plain
Assisted-by: <tool>:<model-version>
AI-Scope: <what the tool generated and the prompt or a short prompt summary>
```

Coding agents must also follow [AGENTS.md](AGENTS.md) before changing files,
creating commits, or opening pull requests.
