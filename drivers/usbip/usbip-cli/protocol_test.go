package main

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func TestParseVHCIStatusAndSelectPort(t *testing.T) {
	sample := `hub port sta spd dev      sockfd local_busid
hs  0000 006 003 00010002 000004 1-1
hs  0001 004 000 00000000 000000 0-0
ss  0008 004 000 00000000 000000 0-0
`
	ports, err := ParseVHCIStatus(sample)
	if err != nil {
		t.Fatalf("ParseVHCIStatus failed: %v", err)
	}
	if len(ports) != 3 {
		t.Fatalf("expected 3 ports, got %d", len(ports))
	}
	if ports[0].IsFree() {
		t.Fatalf("port 0 should not be free")
	}
	if !ports[1].IsFree() || !ports[2].IsFree() {
		t.Fatalf("ports 1 and 2 should be free")
	}

	hsPort, err := SelectFreePort(ports, 3)
	if err != nil || hsPort != 1 {
		t.Fatalf("expected hs port 1, got %d (%v)", hsPort, err)
	}
	ssPort, err := SelectFreePort(ports, usbSpeedSuper)
	if err != nil || ssPort != 8 {
		t.Fatalf("expected ss port 8, got %d (%v)", ssPort, err)
	}
}

func TestReadWireDevice(t *testing.T) {
	var buf bytes.Buffer
	path := make([]byte, 256)
	copy(path, "/sys/devices/pci0000:00/1-2")
	buf.Write(path)

	busid := make([]byte, 32)
	copy(busid, "1-2")
	buf.Write(busid)

	binary.Write(&buf, binary.BigEndian, uint32(1))    // busnum
	binary.Write(&buf, binary.BigEndian, uint32(5))    // devnum
	binary.Write(&buf, binary.BigEndian, uint32(3))    // speed (high)
	binary.Write(&buf, binary.BigEndian, uint16(0x1234))
	binary.Write(&buf, binary.BigEndian, uint16(0x5678))
	binary.Write(&buf, binary.BigEndian, uint16(0x0100))
	buf.Write([]byte{0x00, 0x00, 0x00, 1, 1, 1}) // class..bNumInterfaces
	buf.Write([]byte{0x03, 0x01, 0x02, 0x00})    // 1 interface (HID)

	dev, err := readWireDevice(&buf, true)
	if err != nil {
		t.Fatalf("readWireDevice failed: %v", err)
	}
	if dev.BusID != "1-2" || dev.IDVendor != 0x1234 || dev.IDProduct != 0x5678 {
		t.Fatalf("unexpected device: %+v", dev)
	}
	if dev.DevID() != ((1 << 16) | 5) {
		t.Fatalf("unexpected devid: 0x%08x", dev.DevID())
	}
	if len(dev.Interfaces) != 1 || dev.Interfaces[0].Class != 0x03 {
		t.Fatalf("unexpected interfaces: %+v", dev.Interfaces)
	}
}
