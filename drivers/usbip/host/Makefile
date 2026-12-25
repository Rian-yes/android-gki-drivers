# SPDX-License-Identifier: GPL-2.0
# Out-of-tree Android GKI port of usbip-host.ko (usb_driver interface-level binding).

ifdef USBIP_COMMON_DIR
ccflags-y += -I$(USBIP_COMMON_DIR)
endif

obj-m += usbip-host.o
usbip-host-y := stub_dev.o stub_main.o stub_rx.o stub_tx.o
