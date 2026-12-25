package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	defaultDaemonAddr  = "0.0.0.0:3240"
	defaultDaemonPID   = "/data/local/tmp/usbipd.pid"
	defaultDaemonLog   = "/data/local/tmp/usbipd.log"
	defaultDaemonState = "/data/local/tmp/usbipd.state"
	maxDaemonLogBytes  = 128 * 1024

	opErrNA      = 1
	opErrDevBusy = 2
	opErrDevErr  = 3
)

// DaemonState persists lightweight live readings for the WebUI and status command.
type DaemonState struct {
	Running       bool   `json:"running"`
	PID           int    `json:"pid"`
	Listen        string `json:"listen"`
	StartedAt     int64  `json:"started_at"`
	Requests      uint64 `json:"requests"`
	Imports       uint64 `json:"imports"`
	Errors        uint64 `json:"errors"`
	LastPeer      string `json:"last_peer"`
	LastBusID     string `json:"last_busid"`
	LastEventTime int64  `json:"last_event_time"`
}

type usbipDaemon struct {
	listenAddr string
	pidPath    string
	logPath    string
	statePath  string

	mu    sync.Mutex
	state DaemonState
}

func (d *usbipDaemon) logf(format string, args ...any) {
	line := fmt.Sprintf("%s %s\n", time.Now().Format("2006-01-02 15:04:05"), fmt.Sprintf(format, args...))
	d.mu.Lock()
	defer d.mu.Unlock()
	if fi, err := os.Stat(d.logPath); err == nil && fi.Size() > maxDaemonLogBytes {
		_ = os.WriteFile(d.logPath, []byte(line), 0644)
		return
	}
	f, err := os.OpenFile(d.logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0644)
	if err == nil {
		_, _ = f.WriteString(line)
		_ = f.Close()
	}
}

func (d *usbipDaemon) saveStateLocked() {
	b, err := json.Marshal(d.state)
	if err != nil {
		return
	}
	tmp := d.statePath + ".tmp"
	if os.WriteFile(tmp, b, 0644) == nil {
		_ = os.Rename(tmp, d.statePath)
	}
}

func (d *usbipDaemon) updateState(fn func(s *DaemonState)) {
	d.mu.Lock()
	fn(&d.state)
	d.saveStateLocked()
	d.mu.Unlock()
}

// RunDaemon starts the USB/IP TCP server (usbipd) on listenAddr and blocks until signaled.
func RunDaemon(listenAddr, pidPath, logPath string) error {
	ln, err := net.Listen("tcp", listenAddr)
	if err != nil {
		return fmt.Errorf("listen %s: %w", listenAddr, err)
	}
	defer ln.Close()

	d := &usbipDaemon{
		listenAddr: listenAddr,
		pidPath:    pidPath,
		logPath:    logPath,
		statePath:  defaultDaemonState,
		state: DaemonState{
			Running:   true,
			PID:       os.Getpid(),
			Listen:    listenAddr,
			StartedAt: time.Now().Unix(),
		},
	}

	_ = os.WriteFile(pidPath, []byte(strconv.Itoa(os.Getpid())+"\n"), 0644)
	d.updateState(func(s *DaemonState) {})
	d.logf("usbipd started on %s (pid=%d)", listenAddr, os.Getpid())

	defer func() {
		_ = os.Remove(pidPath)
		d.updateState(func(s *DaemonState) {
			s.Running = false
			s.PID = 0
		})
		d.logf("usbipd stopped")
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		sig := <-sigCh
		d.logf("received signal %s, shutting down", sig)
		_ = ln.Close()
	}()

	for {
		conn, err := ln.Accept()
		if err != nil {
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				continue
			}
			// Listener closed on shutdown
			return nil
		}
		go d.handleConn(conn)
	}
}

func (d *usbipDaemon) handleConn(raw net.Conn) {
	peer := raw.RemoteAddr().String()
	tcp, ok := raw.(*net.TCPConn)
	if !ok {
		_ = raw.Close()
		return
	}
	defer tcp.Close()
	_ = tcp.SetReadDeadline(time.Now().Add(15 * time.Second))

	var hdr [8]byte
	if _, err := io.ReadFull(tcp, hdr[:]); err != nil {
		if err != io.EOF {
			d.logf("read header from %s failed: %v", peer, err)
		}
		return
	}
	ver := uint16(hdr[0])<<8 | uint16(hdr[1])
	code := uint16(hdr[2])<<8 | uint16(hdr[3])
	if ver != usbipVersion {
		d.logf("rejected %s: unsupported version 0x%04x", peer, ver)
		return
	}

	d.updateState(func(s *DaemonState) {
		s.Requests++
		s.LastPeer = peer
		s.LastEventTime = time.Now().Unix()
	})

	switch code {
	case opReqDevlist:
		d.handleDevlist(tcp, peer)
	case opReqImport:
		d.handleImport(tcp, peer)
	default:
		d.logf("unknown opcode 0x%04x from %s", code, peer)
	}
}

func (d *usbipDaemon) handleDevlist(conn *net.TCPConn, peer string) {
	devs, err := ListLocalUSBDevices()
	if err != nil {
		d.logf("devlist error for %s: %v", peer, err)
		_ = writeOpHeader(conn, opRepDevlist, opErrNA)
		return
	}

	var exportable []LocalUSBDevice
	for _, dev := range devs {
		if dev.State == "shared" && dev.PrimaryIntf != "" {
			exportable = append(exportable, dev)
		}
	}

	var buf bytes.Buffer
	_ = writeOpHeader(&buf, opRepDevlist, 0)
	buf.Write([]byte{
		byte(len(exportable) >> 24),
		byte(len(exportable) >> 16),
		byte(len(exportable) >> 8),
		byte(len(exportable)),
	})
	for _, dev := range exportable {
		_ = writeWireDevice(&buf, dev.USBDevice, true)
	}

	_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	if _, err := conn.Write(buf.Bytes()); err != nil {
		d.logf("write devlist reply to %s failed: %v", peer, err)
		return
	}
	d.logf("devlist to %s: %d exportable device(s)", peer, len(exportable))
}

func (d *usbipDaemon) handleImport(conn *net.TCPConn, peer string) {
	var busidBuf [32]byte
	if _, err := io.ReadFull(conn, busidBuf[:]); err != nil {
		d.logf("read import busid from %s failed: %v", peer, err)
		return
	}
	busid := strings.TrimRight(string(busidBuf[:]), "\x00 \r\n\t")
	if !validBusID(busid) {
		d.logf("invalid import busid %q from %s", busid, peer)
		_ = writeOpHeader(conn, opRepImport, opErrNA)
		return
	}

	dev, err := findLocalDevice(busid)
	if err != nil || dev.PrimaryIntf == "" {
		d.logf("import %s from %s rejected: not shared", busid, peer)
		_ = writeOpHeader(conn, opRepImport, opErrNA)
		return
	}
	if dev.UsbipStatus == sdevStUsed {
		d.logf("import %s from %s rejected: already in use", busid, peer)
		_ = writeOpHeader(conn, opRepImport, opErrDevBusy)
		return
	}
	if dev.UsbipStatus != sdevStAvailable {
		d.logf("import %s from %s rejected: device error (status=%d)", busid, peer, dev.UsbipStatus)
		_ = writeOpHeader(conn, opRepImport, opErrDevErr)
		return
	}

	// Send OP_REP_IMPORT header + 312-byte device struct (no interfaces on import reply).
	var buf bytes.Buffer
	_ = writeOpHeader(&buf, opRepImport, 0)
	_ = writeWireDevice(&buf, dev.USBDevice, false)

	_ = conn.SetNoDelay(true)
	_ = conn.SetReadDeadline(time.Time{})
	_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	if _, err := conn.Write(buf.Bytes()); err != nil {
		d.logf("write import reply to %s failed: %v", peer, err)
		return
	}
	_ = conn.SetWriteDeadline(time.Time{})

	// Duplicate fd and hand it off to usbip-host kernel module via sysfs.
	sockFile, err := conn.File()
	if err != nil {
		d.logf("dup socket for %s failed: %v", busid, err)
		d.updateState(func(s *DaemonState) { s.Errors++ })
		return
	}
	defer sockFile.Close()

	sockfdPath := filepath.Join(usbSysfsDevices, dev.PrimaryIntf, "usbip_sockfd")
	payload := fmt.Sprintf("%d\n", sockFile.Fd())
	if err := os.WriteFile(sockfdPath, []byte(payload), 0200); err != nil {
		d.logf("write %s failed for %s (%s): %v", sockfdPath, busid, peer, err)
		d.updateState(func(s *DaemonState) { s.Errors++ })
		return
	}

	d.updateState(func(s *DaemonState) {
		s.Imports++
		s.LastPeer = peer
		s.LastBusID = busid
		s.LastEventTime = time.Now().Unix()
	})
	d.logf("imported %s (%04x:%04x) to %s via %s (fd=%d)",
		busid, dev.IDVendor, dev.IDProduct, peer, dev.PrimaryIntf, sockFile.Fd())
}

// ReadDaemonState inspects the persisted state file and verifies whether the PID is still alive.
func ReadDaemonState(pidPath, statePath string) DaemonState {
	var s DaemonState
	if b, err := os.ReadFile(statePath); err == nil {
		_ = json.Unmarshal(b, &s)
	}
	if pidStr := readSysfsTrim(pidPath); pidStr != "" {
		if pid, err := strconv.Atoi(pidStr); err == nil && pid > 0 {
			if err := syscall.Kill(pid, 0); err == nil {
				s.Running = true
				s.PID = pid
				return s
			}
		}
	}
	s.Running = false
	s.PID = 0
	return s
}
