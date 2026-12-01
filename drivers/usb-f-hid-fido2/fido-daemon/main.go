package main

import (
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"
)

const netlinkKobjectUevent = 15

func openUeventSocket() int {
	fd, err := syscall.Socket(syscall.AF_NETLINK, syscall.SOCK_RAW|syscall.SOCK_NONBLOCK, netlinkKobjectUevent)
	if err != nil {
		return -1
	}
	sa := &syscall.SockaddrNetlink{
		Family: syscall.AF_NETLINK,
		Pid:    uint32(os.Getpid()),
		Groups: 1,
	}
	if err := syscall.Bind(fd, sa); err != nil {
		_ = syscall.Close(fd)
		return -1
	}
	return fd
}

func drainFD(fd int) {
	buf := make([]byte, 4096)
	for {
		_, err := syscall.Read(fd, buf)
		if err != nil {
			return
		}
	}
}

func isDisconnectErr(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, syscall.EIO) || errors.Is(err, syscall.ENODEV) ||
		errors.Is(err, syscall.EPIPE) || errors.Is(err, syscall.ESHUTDOWN) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "shutdown") || strings.Contains(msg, "input/output")
}

func runDaemon(store *KeyStore, touchMode, touchCombo string, composite bool) {
	hidDev, err := setupUSBGadget(composite, false)
	if err != nil {
		if !composite || !isTetheringActive() {
			log.Fatalf("[!] USB gadget setup failed: %v", err)
		}
		log.Printf("[*] Starting in standby: %v", err)
	}

	rawFD := -1
	if hidDev != "" {
		rawFD, err = syscall.Open(hidDev, syscall.O_RDWR|syscall.O_NONBLOCK, 0)
		if err != nil {
			log.Fatalf("[!] Cannot open %s: %v", hidDev, err)
		}
	}
	var fdMu sync.RWMutex
	defer func() {
		fdMu.Lock()
		if rawFD >= 0 {
			_ = syscall.Close(rawFD)
		}
		fdMu.Unlock()
	}()

	ueventFD := openUeventSocket()
	if ueventFD >= 0 {
		defer syscall.Close(ueventFD)
	}

	var pipeFDs [2]int
	if err := syscall.Pipe2(pipeFDs[:], syscall.O_NONBLOCK); err != nil {
		log.Fatalf("[!] Pipe2 failed: %v", err)
	}
	wakeR, wakeW := pipeFDs[0], pipeFDs[1]
	defer syscall.Close(wakeR)
	defer syscall.Close(wakeW)

	autoTouch := touchMode == "auto"
	var touchFn TouchFunc
	switch touchMode {
	case "auto":
		touchFn = nil
	case "manual":
		touchFn = func(rpID, action, userName string, stopCh <-chan struct{}) bool {
			return waitComboOrCancel(touchCombo, rpID, action, userName, stopCh)
		}
	case "stdin":
		touchFn = waitStdinOrCancel
	default:
		// Allow passing a combo directly as --touch=power+power etc.
		combo := touchMode
		touchFn = func(rpID, action, userName string, stopCh <-chan struct{}) bool {
			return waitComboOrCancel(combo, rpID, action, userName, stopCh)
		}
	}

	writePkt := func(pkt []byte) bool {
		if len(pkt) != 64 {
			return false
		}
		for i := 0; i < 25; i++ {
			fdMu.RLock()
			fd := rawFD
			var werr error
			if fd >= 0 {
				_, werr = syscall.Write(fd, pkt)
			} else {
				werr = syscall.ENODEV
			}
			fdMu.RUnlock()
			if werr == nil {
				return true
			}
			if werr == syscall.EAGAIN || werr == syscall.EWOULDBLOCK {
				time.Sleep(20 * time.Millisecond)
				continue
			}
			return false
		}
		return false
	}

	session := NewCTAPSession(store, writePkt, touchFn, autoTouch)

	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-sigCh
		log.Printf("[*] Shutting down FIDO2 daemon cleanly...")
		session.Stop()
		_, _ = syscall.Write(wakeW, []byte{1})
	}()

	udc := detectUDC()
	log.Printf("🌟 FIDO2 Security Key online (%s, touch=%s, composite=%v, keys=%s)", hidDev, touchMode, composite, store.Dir)

	wasDisconnected := rawFD < 0
	enumerating := false
	lastRebindAt := time.Time{}
	pktBuf := make([]byte, 64)

	relinkCompositeIfNeeded := func() {
		if !composite {
			return
		}
		if isTetheringActive() {
			if _, err := os.Lstat(linkPath); err == nil {
				fdMu.Lock()
				if rawFD >= 0 {
					_ = syscall.Close(rawFD)
					rawFD = -1
				}
				fdMu.Unlock()
				unlinkHidPreserveOthers()
				wasDisconnected = true
			}
			return
		}
		if isGadgetBound(true) && rawFD >= 0 {
			return
		}
		if !lastRebindAt.IsZero() && time.Since(lastRebindAt) < 3*time.Second {
			return
		}
		lastRebindAt = time.Now()
		time.Sleep(300 * time.Millisecond) // Let Android init finish any active USB mode switch
		if newDev, berr := setupUSBGadget(true, false); berr == nil {
			if newFD, oerr := syscall.Open(newDev, syscall.O_RDWR|syscall.O_NONBLOCK, 0); oerr == nil {
				fdMu.Lock()
				if rawFD >= 0 {
					_ = syscall.Close(rawFD)
				}
				rawFD = newFD
				fdMu.Unlock()
			}
		}
	}

	for session.running.Load() {
		if wasDisconnected {
			relinkCompositeIfNeeded()

			timeoutMs := 2000
			if ueventFD >= 0 && !enumerating {
				timeoutMs = -1 // 0% CPU sleep until uevent or wake pipe
			} else if enumerating {
				timeoutMs = 200
			}
			pfds := []pollFD{{fd: int32(wakeR), events: pollIn}}
			if ueventFD >= 0 {
				pfds = append(pfds, pollFD{fd: int32(ueventFD), events: pollIn})
			}
			_, _ = linuxPoll(pfds, timeoutMs)
			if !session.running.Load() {
				break
			}
			if pfds[0].revents&pollIn != 0 {
				break
			}
			if ueventFD >= 0 && len(pfds) > 1 && pfds[1].revents&pollIn != 0 {
				drainFD(ueventFD)
				relinkCompositeIfNeeded()
			}

			state := readUDCState(udc)
			fdMu.RLock()
			hasFD := rawFD >= 0
			fdMu.RUnlock()
			if state != "configured" || !hasFD || (composite && isTetheringActive()) {
				// Only poll briefly during active USB host enumeration (default/addressed);
				// chargers and tethering stay at 0% CPU (timeoutMs=-1).
				enumerating = !isTetheringActive() && (state == "default" || state == "addressed")
				continue
			}
			enumerating = false
			wasDisconnected = false
			log.Printf("[✓] USB connection restored (%s)", state)
			continue
		}

		fdMu.RLock()
		curFD := rawFD
		fdMu.RUnlock()

		pfds := []pollFD{
			{fd: int32(curFD), events: pollIn},
			{fd: int32(wakeR), events: pollIn},
		}
		if ueventFD >= 0 {
			pfds = append(pfds, pollFD{fd: int32(ueventFD), events: pollIn})
		}
		_, perr := linuxPoll(pfds, -1)
		if perr != nil {
			if perr == syscall.EINTR {
				continue
			}
			break
		}
		if !session.running.Load() || pfds[1].revents&pollIn != 0 {
			break
		}
		if ueventFD >= 0 && len(pfds) > 2 && pfds[2].revents&pollIn != 0 {
			drainFD(ueventFD)
			relinkCompositeIfNeeded()
		}
		if pfds[0].revents&(pollErr|pollHup) != 0 && pfds[0].revents&pollIn == 0 {
			wasDisconnected = true
			log.Printf("[!] USB suspended/disconnected. Sleeping at 0%% CPU...")
			continue
		}

		for session.running.Load() {
			fdMu.RLock()
			curFD = rawFD
			fdMu.RUnlock()
			n, rerr := syscall.Read(curFD, pktBuf)
			if rerr != nil {
				if rerr == syscall.EAGAIN || rerr == syscall.EWOULDBLOCK {
					break
				}
				if isDisconnectErr(rerr) {
					wasDisconnected = true
					log.Printf("[!] USB suspended/disconnected (%v). Sleeping at 0%% CPU...", rerr)
				}
				break
			}
			if n == 64 {
				cp := make([]byte, 64)
				copy(cp, pktBuf)
				session.ProcessPacket(cp)
			}
		}
	}
}

func main() {
	touchMode := flag.String("touch", "manual", "User presence mode: manual | auto | stdin")
	touchCombo := flag.String("combo", "power+voldown", "Manual touch key combo: power+voldown | volup+voldown | volup | voldown")
	composite := flag.Bool("composite", true, "Keep existing USB functions (MTP/ADB) alongside FIDO2")
	keysDir := flag.String("keys-dir", "", "Override key storage directory")
	flag.Parse()

	store := NewKeyStore(*keysDir)
	_ = store.Init()

	cmd := "daemon"
	if flag.NArg() > 0 {
		cmd = strings.ToLower(flag.Arg(0))
	}

	switch cmd {
	case "daemon", "start", "1", "2":
		mode := *touchMode
		if cmd == "2" {
			mode = "auto"
		} else if cmd == "1" {
			mode = "stdin"
		}
		runDaemon(store, mode, *touchCombo, *composite)
	case "list", "3":
		creds, err := store.ListCredentials()
		if err != nil {
			log.Fatalf("list error: %v", err)
		}
		fmt.Printf("Stored Passkeys (%d total):\n", len(creds))
		for i, c := range creds {
			fmt.Printf("  %d. RP: %s | User: %s (%s) | Signs: %d\n", i+1, c.RPID, c.UserName, c.UserDisplayName, c.SignCount)
		}
	case "reset-pin", "4":
		store.ResetPIN()
		fmt.Println("[✓] Security Key PIN removed.")
	case "bind", "5":
		if _, err := setupUSBGadget(*composite, true); err != nil {
			log.Fatalf("bind error: %v", err)
		}
	case "unbind", "6":
		teardownUSBGadget()
	default:
		fmt.Println("Usage: fido_key [--touch=manual|auto|stdin] [--composite=true|false] [daemon|list|reset-pin|bind|unbind]")
		os.Exit(1)
	}
}
