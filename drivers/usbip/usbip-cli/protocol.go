package main

import (
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"strings"
	"time"
)

const (
	usbipVersion    = 0x0111
	opReqDevlist    = 0x8005
	opRepDevlist    = 0x0005
	opReqImport     = 0x8003
	opRepImport     = 0x0003
	defaultPort     = "3240"
	usbSpeedSuper   = 5
	wireDeviceBytes = 256 + 32 + 4*3 + 2*3 + 1*6 // 312 bytes
)

// USBDevice represents a remote USB device exported by a USB/IP server (e.g. usbipd-win).
type USBDevice struct {
	Path              string
	BusID             string
	BusNum            uint32
	DevNum            uint32
	Speed             uint32
	IDVendor          uint16
	IDProduct         uint16
	BCDDevice         uint16
	BDeviceClass      uint8
	BDeviceSubClass   uint8
	BDeviceProtocol   uint8
	BConfigurationVal uint8
	BNumConfigs       uint8
	BNumInterfaces    uint8
	Interfaces        []USBInterface
}

// USBInterface represents a single USB interface descriptor from OP_REP_DEVLIST.
type USBInterface struct {
	Class    uint8
	SubClass uint8
	Protocol uint8
}

// DevID returns the packed (busnum << 16) | devnum identifier expected by vhci_hcd.
func (d USBDevice) DevID() uint32 {
	return (d.BusNum << 16) | (d.DevNum & 0xffff)
}

// SpeedName returns a human-readable USB speed string.
func SpeedName(speed uint32) string {
	switch speed {
	case 1:
		return "low (1.5 Mbps)"
	case 2:
		return "full (12 Mbps)"
	case 3:
		return "high (480 Mbps)"
	case 4:
		return "wireless"
	case 5:
		return "super (5 Gbps)"
	case 6:
		return "super+ (10 Gbps)"
	default:
		return fmt.Sprintf("unknown (%d)", speed)
	}
}

func dialUSBIP(host string) (*net.TCPConn, error) {
	addr := host
	if !strings.Contains(host, ":") {
		addr = net.JoinHostPort(host, defaultPort)
	}
	conn, err := net.DialTimeout("tcp", addr, 10*time.Second)
	if err != nil {
		return nil, fmt.Errorf("connect %s: %w", addr, err)
	}
	return conn.(*net.TCPConn), nil
}

func writeOpHeader(w io.Writer, code uint16, status uint32) error {
	var hdr [8]byte
	binary.BigEndian.PutUint16(hdr[0:2], usbipVersion)
	binary.BigEndian.PutUint16(hdr[2:4], code)
	binary.BigEndian.PutUint32(hdr[4:8], status)
	_, err := w.Write(hdr[:])
	return err
}

func readOpHeader(r io.Reader, expectedCode uint16) (uint32, error) {
	var hdr [8]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return 0, fmt.Errorf("read header: %w", err)
	}
	ver := binary.BigEndian.Uint16(hdr[0:2])
	code := binary.BigEndian.Uint16(hdr[2:4])
	status := binary.BigEndian.Uint32(hdr[4:8])
	if ver != usbipVersion {
		return 0, fmt.Errorf("unexpected usbip version 0x%04x (want 0x%04x)", ver, usbipVersion)
	}
	if code != expectedCode {
		return 0, fmt.Errorf("unexpected op code 0x%04x (want 0x%04x)", code, expectedCode)
	}
	return status, nil
}

func readWireDevice(r io.Reader, withInterfaces bool) (USBDevice, error) {
	var buf [wireDeviceBytes]byte
	if _, err := io.ReadFull(r, buf[:]); err != nil {
		return USBDevice{}, fmt.Errorf("read device: %w", err)
	}

	d := USBDevice{
		Path:              strings.TrimRight(string(buf[0:256]), "\x00"),
		BusID:             strings.TrimRight(string(buf[256:288]), "\x00"),
		BusNum:            binary.BigEndian.Uint32(buf[288:292]),
		DevNum:            binary.BigEndian.Uint32(buf[292:296]),
		Speed:             binary.BigEndian.Uint32(buf[296:300]),
		IDVendor:          binary.BigEndian.Uint16(buf[300:302]),
		IDProduct:         binary.BigEndian.Uint16(buf[302:304]),
		BCDDevice:         binary.BigEndian.Uint16(buf[304:306]),
		BDeviceClass:      buf[306],
		BDeviceSubClass:   buf[307],
		BDeviceProtocol:   buf[308],
		BConfigurationVal: buf[309],
		BNumConfigs:       buf[310],
		BNumInterfaces:    buf[311],
	}

	if withInterfaces && d.BNumInterfaces > 0 {
		ifBuf := make([]byte, int(d.BNumInterfaces)*4)
		if _, err := io.ReadFull(r, ifBuf); err != nil {
			return USBDevice{}, fmt.Errorf("read %d interfaces: %w", d.BNumInterfaces, err)
		}
		d.Interfaces = make([]USBInterface, d.BNumInterfaces)
		for i := 0; i < int(d.BNumInterfaces); i++ {
			off := i * 4
			d.Interfaces[i] = USBInterface{
				Class:    ifBuf[off],
				SubClass: ifBuf[off+1],
				Protocol: ifBuf[off+2],
			}
		}
	}

	return d, nil
}

// ListRemoteDevices queries a USB/IP server for all exported USB devices.
func ListRemoteDevices(host string) ([]USBDevice, error) {
	conn, err := dialUSBIP(host)
	if err != nil {
		return nil, err
	}
	defer conn.Close()

	if err := writeOpHeader(conn, opReqDevlist, 0); err != nil {
		return nil, fmt.Errorf("send OP_REQ_DEVLIST: %w", err)
	}
	status, err := readOpHeader(conn, opRepDevlist)
	if err != nil {
		return nil, err
	}
	if status != 0 {
		return nil, fmt.Errorf("server returned devlist error status %d", status)
	}

	var countBuf [4]byte
	if _, err := io.ReadFull(conn, countBuf[:]); err != nil {
		return nil, fmt.Errorf("read device count: %w", err)
	}
	count := binary.BigEndian.Uint32(countBuf[:])
	devices := make([]USBDevice, 0, count)
	for i := uint32(0); i < count; i++ {
		dev, err := readWireDevice(conn, true)
		if err != nil {
			return nil, err
		}
		devices = append(devices, dev)
	}
	return devices, nil
}

// writeWireDevice serializes a USBDevice into the 312-byte USB/IP wire format.
// If withInterfaces is true (OP_REP_DEVLIST), appends 4 bytes per interface.
func writeWireDevice(w io.Writer, d USBDevice, withInterfaces bool) error {
	var buf [wireDeviceBytes]byte
	copy(buf[0:255], d.Path)
	copy(buf[256:287], d.BusID)
	binary.BigEndian.PutUint32(buf[288:292], d.BusNum)
	binary.BigEndian.PutUint32(buf[292:296], d.DevNum)
	binary.BigEndian.PutUint32(buf[296:300], d.Speed)
	binary.BigEndian.PutUint16(buf[300:302], d.IDVendor)
	binary.BigEndian.PutUint16(buf[302:304], d.IDProduct)
	binary.BigEndian.PutUint16(buf[304:306], d.BCDDevice)
	buf[306] = d.BDeviceClass
	buf[307] = d.BDeviceSubClass
	buf[308] = d.BDeviceProtocol
	buf[309] = d.BConfigurationVal
	buf[310] = d.BNumConfigs
	buf[311] = d.BNumInterfaces

	if _, err := w.Write(buf[:]); err != nil {
		return fmt.Errorf("write device: %w", err)
	}
	if withInterfaces && len(d.Interfaces) > 0 {
		ifBuf := make([]byte, len(d.Interfaces)*4)
		for i, intf := range d.Interfaces {
			off := i * 4
			ifBuf[off] = intf.Class
			ifBuf[off+1] = intf.SubClass
			ifBuf[off+2] = intf.Protocol
		}
		if _, err := w.Write(ifBuf); err != nil {
			return fmt.Errorf("write %d interfaces: %w", len(d.Interfaces), err)
		}
	}
	return nil
}

// ImportRemoteDevice sends OP_REQ_IMPORT for busid and returns the open TCPConn and device metadata.
// Caller owns the returned TCPConn on success.
func ImportRemoteDevice(host, busid string) (*net.TCPConn, USBDevice, error) {
	if len(busid) == 0 || len(busid) >= 32 {
		return nil, USBDevice{}, fmt.Errorf("invalid busid %q", busid)
	}
	conn, err := dialUSBIP(host)
	if err != nil {
		return nil, USBDevice{}, err
	}

	var req [8 + 32]byte
	binary.BigEndian.PutUint16(req[0:2], usbipVersion)
	binary.BigEndian.PutUint16(req[2:4], opReqImport)
	binary.BigEndian.PutUint32(req[4:8], 0)
	copy(req[8:40], busid)
	if _, err := conn.Write(req[:]); err != nil {
		conn.Close()
		return nil, USBDevice{}, fmt.Errorf("send OP_REQ_IMPORT: %w", err)
	}

	status, err := readOpHeader(conn, opRepImport)
	if err != nil {
		conn.Close()
		return nil, USBDevice{}, err
	}
	if status != 0 {
		conn.Close()
		return nil, USBDevice{}, fmt.Errorf("server rejected import for busid %q (status=%d)", busid, status)
	}

	dev, err := readWireDevice(conn, false)
	if err != nil {
		conn.Close()
		return nil, USBDevice{}, err
	}
	return conn, dev, nil
}
