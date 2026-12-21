# Android GKI USB/IP Client (`usbip-core.ko` + `vhci-hcd.ko`)

Share USB devices from a Windows PC (`usbipd-win`) to a rooted Android GKI device over Wi-Fi/TCP.

---

## Components

- **Kernel Modules (built via [`.github/workflows/build-usbip.yml`](../../.github/workflows/build-usbip.yml)):**
  - `usbip-core.ko` — USB/IP core protocol and socket helpers
  - `vhci-hcd.ko` — Virtual USB Host Controller (`vhci_hcd`, 8 HS + 8 SS ports)
- **Userspace CLI ([`usbip-cli/`](usbip-cli/)):**
  - Zero-dependency static `aarch64` Go binary (`usbip list`, `usbip attach`, `usbip detach`, `usbip port`)
- **KernelSU / Magisk Packaging ([`packaging/`](packaging/)):**
  - `service.sh` — Auto-loads `usbip-core.ko` + `vhci-hcd.ko` and applies `sepolicy.rule` (supports late-load / `dfroot`)
  - `sepolicy.rule` — Allows `kernel` (`vhci_tx`/`vhci_rx`) to send/receive on `ksu`/`su`/`magisk` `tcp_socket`s (fixes `xmit failed -13`)
  - `webroot/index.html` — KernelSU WebUI to list, attach, detach, and quick-mount USB/IP storage drives to `/sdcard/USB_Drives/<Label>` via `nsenter --mount=/proc/1/ns/mnt`
- **Windows Helper ([`windows/usbip-share.ps1`](windows/usbip-share.ps1)):**
  - Elevated PowerShell manager for `usbipd-win` (uses non-forced `usbipd bind` by default so devices auto-restore to Windows on disconnect)

---

## Hardware-Verified Device Types (`SM-A356E`, `5.15.153`)

- **USB Mass Storage / UAS (`0bc2:ab76` Seagate 2 TB exFAT):** Enumerates as `/dev/block/sdX1`; quick-mounted to `/sdcard/USB_Drives/<Label>` for all Android apps.
- **USB Mouse & Keyboard (`32c2:0018`, `1a2c:0023`):** Registers in `/proc/bus/input/devices` (`event*`) with live cursor and typing.
- **USB Wi-Fi + Bluetooth (`0bda:d723` RTL8723DU):** Creates `wlan1` (`rtw_8723du`) and `hci0` (`btusb`/`btrtl` with firmware loaded).

---

## Related Documentation

- [`docs/USBIP-DEVICE-PROBE.md`](../../docs/USBIP-DEVICE-PROBE.md) — Device fingerprint & KMI symbol verification
- [`docs/USBIP-HOST-ANALYSIS.md`](../../docs/USBIP-HOST-ANALYSIS.md) — Why `usbip-host.ko` (Android → Windows) is not included (`usb_register_device_driver` missing in GKI 5.15 KMI)
