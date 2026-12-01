# Hardened USB HID Gadget (`usb_f_hid_fix.ko`) & FIDO2 Security Key

This directory contains the hardened Android GKI USB HID Gadget kernel module (`usb_f_hid_fix.ko`), the zero-dependency native Go FIDO2 daemon (`fido-daemon/` -> `fido_key`), the KernelSU/Magisk module packaging (`packaging-f-hid/`), a read-only device compatibility verifier (`scripts/verify-fido-support.sh`), and the legacy Termux Python emulator (`userspace/`).

## Contents
- `f_hid_fix/` — Patched `f_hid.c` driver source, `Makefile`, and reference `Module.symvers`
  - Fixes **CVE-2026-31606** (`cdev_alloc` + KMI-exported `cdev_device_add` in `hidg_alloc`/`hidg_free`) so `/dev/hidg0` survives USB selective suspend / UDC rebinds while open
  - Safe `rmmod` alias tracking in `hidg_modinit()`/`hidg_modexit()`
  - Endpoint & write-queue disconnect guards
- `fido-daemon/` — Pure-Go static ARM64 FIDO2/CTAP2 daemon (`CGO_ENABLED=0`, zero Termux/Python dependency)
  - Stores passkeys & `pin.json` in `/data/adb/fido_keys` (survives module updates)
  - Composite USB gadget mode (`--composite=true`) preserves `mtp`/`adb` alongside `f_hid`, and automatically yields `f_hid` during USB Tethering (`rndis`/`ncm`)
  - Sleeps at `0%` CPU on `NETLINK_KOBJECT_UEVENT` when unplugged or on a charger
  - Supports custom hardware-key touch combinations (`power+voldown`, `volup+voldown`, `power+power`, etc.)
- `packaging-f-hid/` — Magisk/KernelSU module scripts & WebUI
  - `customize.sh` — Interactive Volume-key installer (mode + Golden Disc touch combo)
  - `service.sh` — Loads `usb_f_hid_fix.ko` and starts `bin/fido_key` automatically at boot
  - `action.sh` — 1-tap toggle between `auto` and `manual` verification
  - `webroot/index.html` — KernelSU WebUI for mode/combo switching, live status, and `/sdcard/Download` passkey import/export
- `scripts/verify-fido-support.sh` — Read-only device probe (`su -c "sh verify-fido-support.sh"`) that checks GKI config, KMI symbols in `/proc/kallsyms`, UDC, and ConfigFS, and emits `fido-device-profile.txt`
- `userspace/` — Legacy Termux Python emulator (`fido_touch_key.py` + `run_fido.sh`)

## CI Workflow & Full Guide
- Parameterized Workflow: [`.github/workflows/build-f-hid.yml`](../../.github/workflows/build-f-hid.yml) (supports any public ACK `kbranch` + `kcommit`, builds `.ko` + static `fido_key` + flashable `.zip`)
- Detailed guide: [`docs/f_hid_hardening_and_fido2_guide.md`](../../docs/f_hid_hardening_and_fido2_guide.md)
