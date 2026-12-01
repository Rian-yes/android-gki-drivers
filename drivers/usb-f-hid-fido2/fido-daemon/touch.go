package main

import (
	"bufio"
	"encoding/binary"
	"log"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

const (
	evKey        = 0x01
	keyVolumeDn  = 114
	keyVolumeUp  = 115
	keyPower     = 116
	touchTimeout = 30 * time.Second
)

type keyPressEvent struct {
	code uint16
	at   time.Time
}

func parseComboCounts(combo string) map[uint16]int {
	if combo == "" {
		combo = "power+voldown"
	}
	needed := map[uint16]int{}
	for _, tok := range strings.Split(strings.ToLower(strings.TrimSpace(combo)), "+") {
		switch strings.TrimSpace(tok) {
		case "power", "pwr":
			needed[keyPower]++
		case "volup", "vol+":
			needed[keyVolumeUp]++
		case "voldown", "voldn", "vol-":
			needed[keyVolumeDn]++
		}
	}
	if len(needed) == 0 {
		needed[keyPower] = 1
		needed[keyVolumeDn] = 1
	}
	return needed
}

func comboMatched(needed map[uint16]int, history []keyPressEvent, now time.Time) bool {
	const window = 1200 * time.Millisecond
	counts := map[uint16]int{}
	for _, ev := range history {
		if now.Sub(ev.at) <= window {
			counts[ev.code]++
		}
	}
	for code, req := range needed {
		if counts[code] < req {
			return false
		}
	}
	return true
}

// waitComboOrCancel listens on /dev/input/event* for any custom combo of power, volup, voldown
// (including repeated presses like power+power or 2/3-button chords like power+voldown).
func waitComboOrCancel(combo, rpID, action, userName string, stopCh <-chan struct{}) bool {
	needed := parseComboCounts(combo)
	log.Printf("[TOUCH REQUIRED] %s for %s (%s) — press [%s] within 30s", action, rpID, userName, combo)

	paths, _ := filepath.Glob("/dev/input/event*")
	var fds []int
	for _, p := range paths {
		fd, err := syscall.Open(p, syscall.O_RDONLY|syscall.O_NONBLOCK, 0)
		if err == nil {
			fds = append(fds, fd)
		}
	}
	defer func() {
		for _, fd := range fds {
			_ = syscall.Close(fd)
		}
	}()

	if len(fds) == 0 {
		log.Printf("[!] No /dev/input/event* readable; falling back to auto-approve")
		return true
	}

	deadline := time.Now().Add(touchTimeout)
	buf := make([]byte, 24*8)
	var history []keyPressEvent

	for time.Now().Before(deadline) {
		select {
		case <-stopCh:
			return false
		default:
		}

		for _, fd := range fds {
			n, err := syscall.Read(fd, buf)
			if err != nil || n < 24 {
				continue
			}
			for off := 0; off+24 <= n; off += 24 {
				evType := binary.LittleEndian.Uint16(buf[off+16 : off+18])
				evCode := binary.LittleEndian.Uint16(buf[off+18 : off+20])
				evVal := int32(binary.LittleEndian.Uint32(buf[off+20 : off+24]))
				if evType != evKey || evVal != 1 {
					continue
				}
				if evCode != keyPower && evCode != keyVolumeUp && evCode != keyVolumeDn {
					continue
				}
				now := time.Now()
				history = append(history, keyPressEvent{code: evCode, at: now})
				// Prune events older than 1.5s
				cut := 0
				for cut < len(history) && now.Sub(history[cut].at) > 1500*time.Millisecond {
					cut++
				}
				if cut > 0 {
					history = history[cut:]
				}
				if comboMatched(needed, history, now) {
					log.Printf("[✓] [%s] pressed! User Presence verified.", combo)
					return true
				}
			}
		}
		time.Sleep(40 * time.Millisecond)
	}

	log.Printf("[✗] Touch timed out.")
	return false
}

// waitStdinOrCancel prompts on stdin when running interactively in a terminal.
func waitStdinOrCancel(rpID, action, userName string, stopCh <-chan struct{}) bool {
	log.Printf("[TOUCH REQUIRED] %s for %s (%s) — press [ENTER] to touch (or 'c' to cancel)", action, rpID, userName)

	res := make(chan bool, 1)
	go func() {
		reader := bufio.NewReader(os.Stdin)
		line, err := reader.ReadString('\n')
		if err != nil {
			res <- false
			return
		}
		res <- strings.ToLower(strings.TrimSpace(line)) != "c"
	}()

	select {
	case <-stopCh:
		return false
	case ok := <-res:
		return ok
	case <-time.After(touchTimeout):
		return false
	}
}
