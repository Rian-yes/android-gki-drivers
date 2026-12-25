package main

import (
	"bytes"
	"testing"
)

func TestWriteAndReadWireDeviceRoundTrip(t *testing.T) {
	in := USBDevice{
		Path:              "/sys/devices/platform/13200000.usb/xhci-hcd.1.auto/usb1/1-1",
		BusID:             "1-1",
		BusNum:            1,
		DevNum:            3,
		Speed:             3,
		IDVendor:          0x0781,
		IDProduct:         0x5567,
		BCDDevice:         0x0100,
		BDeviceClass:      0x00,
		BDeviceSubClass:   0x00,
		BDeviceProtocol:   0x00,
		BConfigurationVal: 1,
		BNumConfigs:       1,
		BNumInterfaces:    2,
		Interfaces: []USBInterface{
			{Class: 0x08, SubClass: 0x06, Protocol: 0x50},
			{Class: 0x03, SubClass: 0x01, Protocol: 0x02},
		},
	}

	// OP_REP_DEVLIST (with interfaces)
	var buf bytes.Buffer
	if err := writeWireDevice(&buf, in, true); err != nil {
		t.Fatalf("writeWireDevice(true): %v", err)
	}
	if buf.Len() != wireDeviceBytes+8 {
		t.Fatalf("expected %d bytes, got %d", wireDeviceBytes+8, buf.Len())
	}
	got, err := readWireDevice(&buf, true)
	if err != nil {
		t.Fatalf("readWireDevice(true): %v", err)
	}
	if got.BusID != in.BusID || got.IDVendor != in.IDVendor || got.IDProduct != in.IDProduct || got.Speed != in.Speed {
		t.Fatalf("round-trip mismatch: got %+v want %+v", got, in)
	}
	if len(got.Interfaces) != 2 || got.Interfaces[0].Class != 0x08 || got.Interfaces[1].Class != 0x03 {
		t.Fatalf("interface round-trip mismatch: %+v", got.Interfaces)
	}

	// OP_REP_IMPORT (without interfaces)
	buf.Reset()
	if err := writeWireDevice(&buf, in, false); err != nil {
		t.Fatalf("writeWireDevice(false): %v", err)
	}
	if buf.Len() != wireDeviceBytes {
		t.Fatalf("expected %d bytes, got %d", wireDeviceBytes, buf.Len())
	}
	gotNoIf, err := readWireDevice(&buf, false)
	if err != nil {
		t.Fatalf("readWireDevice(false): %v", err)
	}
	if gotNoIf.BusID != "1-1" || gotNoIf.BNumInterfaces != 2 {
		t.Fatalf("import mismatch: %+v", gotNoIf)
	}
}

func TestSpeedStringToCode(t *testing.T) {
	cases := map[string]uint32{
		"1.5":   1,
		"12":    2,
		"480":   3,
		"5000":  5,
		"10000": 6,
		"20000": 6,
		"":      0,
	}
	for in, want := range cases {
		if got := SpeedStringToCode(in); got != want {
			t.Errorf("SpeedStringToCode(%q) = %d, want %d", in, got, want)
		}
	}
}

func TestFriendlyClassName(t *testing.T) {
	if got := FriendlyClassName(0, []LocalInterface{{Class: 0x08}}); got != "Storage Drive" {
		t.Fatalf("got %q", got)
	}
	if got := FriendlyClassName(0xef, []LocalInterface{{Class: 0xe0}, {Class: 0xff}}); got != "Wireless / BT" {
		t.Fatalf("got %q", got)
	}
	if got := FriendlyClassName(0x03, nil); got != "HID (Input)" {
		t.Fatalf("got %q", got)
	}
}

func TestParseProcNetDev(t *testing.T) {
	sample := `Inter-|   Receive                                                |  Transmit
 face |bytes    packets errs drop fifo frame compressed multicast|bytes    packets errs drop fifo colls carrier compressed
    lo: 1234567 100 0 0 0 0 0 0 1234567 100 0 0 0 0 0 0
dummy0:    1000  10 0 0 0 0 0 0    2000  10 0 0 0 0 0 0
 wlan0: 9876543 500 0 0 0 0 0 0 4567890 400 0 0 0 0 0 0
`
	ns := ParseProcNetDev(sample)
	if ns.Interface != "wlan0" || ns.RxBytes != 9876543 || ns.TxBytes != 4567890 {
		t.Fatalf("unexpected NetStats: %+v", ns)
	}
}

func TestValidBusID(t *testing.T) {
	if !validBusID("1-1") || !validBusID("2-1.4") {
		t.Fatalf("expected valid busids")
	}
	if validBusID("") || validBusID("../1-1") || validBusID("1-1\n") || validBusID("a/b") {
		t.Fatalf("expected invalid busids rejected")
	}
}
