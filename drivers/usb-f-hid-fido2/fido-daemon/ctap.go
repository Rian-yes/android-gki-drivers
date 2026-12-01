package main

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"log"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

var aaguid = make([]byte, 16)

// TouchFunc prompts or waits for User Presence (physical key / auto / stdin).
// Must return true if approved, false if cancelled/timed out, and respect stopCh.
type TouchFunc func(rpID, action, userName string, stopCh <-chan struct{}) bool

type WriteFunc func(pkt []byte) bool

type CTAPSession struct {
	store     *KeyStore
	writePkt  WriteFunc
	touchFn   TouchFunc
	autoTouch bool

	nextCID  uint32
	rxCID    uint32
	hasRxCID bool
	rxCmd    byte
	rxLen    int
	rxSeq    byte
	rxBuf    []byte

	ephPriv  *ecdh.PrivateKey
	pinToken []byte

	writeMu sync.Mutex
	running atomic.Bool

	keepaliveMu     sync.Mutex
	activeCancelCh  chan struct{}
}

func NewCTAPSession(store *KeyStore, writePkt WriteFunc, touchFn TouchFunc, autoTouch bool) *CTAPSession {
	s := &CTAPSession{
		store:     store,
		writePkt:  writePkt,
		touchFn:   touchFn,
		autoTouch: autoTouch,
		nextCID:   0x01020304,
	}
	s.running.Store(true)
	return s
}

func (s *CTAPSession) Stop() {
	s.running.Store(false)
	s.cancelKeepalive()
}

func (s *CTAPSession) cancelKeepalive() {
	s.keepaliveMu.Lock()
	if s.activeCancelCh != nil {
		select {
		case <-s.activeCancelCh:
		default:
			close(s.activeCancelCh)
		}
	}
	s.keepaliveMu.Unlock()
}

func (s *CTAPSession) sendResp(cid uint32, cmd byte, payload []byte) {
	if !s.running.Load() {
		return
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if !s.running.Load() {
		return
	}

	totalLen := len(payload)
	pkt := make([]byte, 64)
	binary.BigEndian.PutUint32(pkt[0:4], cid)
	pkt[4] = cmd
	binary.BigEndian.PutUint16(pkt[5:7], uint16(totalLen))
	first := totalLen
	if first > 57 {
		first = 57
	}
	copy(pkt[7:], payload[:first])
	if !s.writePkt(pkt) {
		return
	}

	offset := 57
	var seq byte
	for offset < totalLen && s.running.Load() {
		cont := make([]byte, 64)
		binary.BigEndian.PutUint32(cont[0:4], cid)
		cont[4] = seq
		end := offset + 59
		if end > totalLen {
			end = totalLen
		}
		copy(cont[5:], payload[offset:end])
		if !s.writePkt(cont) {
			return
		}
		offset += 59
		seq++
	}
}

func (s *CTAPSession) sendKeepalive(cid uint32, status byte) {
	if !s.running.Load() {
		return
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if !s.running.Load() {
		return
	}
	pkt := make([]byte, 64)
	binary.BigEndian.PutUint32(pkt[0:4], cid)
	pkt[4] = 0xBB
	binary.BigEndian.PutUint16(pkt[5:7], 1)
	pkt[7] = status
	s.writePkt(pkt)
}

func (s *CTAPSession) requestUserPresence(cid uint32, rpID, action, userName string) bool {
	if rpID == "SelectDevice" || rpID == ".dummy" {
		log.Printf("[AUTO-TOUCH] Device probe (%s) acknowledged", rpID)
		return true
	}
	if s.autoTouch {
		log.Printf("[AUTO-TOUCH] %s for %s (%s)", action, rpID, userName)
		return true
	}

	stopCh := make(chan struct{})
	s.keepaliveMu.Lock()
	s.activeCancelCh = stopCh
	s.keepaliveMu.Unlock()

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		ticker := time.NewTicker(80 * time.Millisecond)
		defer ticker.Stop()
		s.sendKeepalive(cid, 0x02) // STATUS_UPNEEDED
		for {
			select {
			case <-stopCh:
				return
			case <-ticker.C:
				if !s.running.Load() {
					return
				}
				s.sendKeepalive(cid, 0x02)
			}
		}
	}()

	approved := false
	if s.touchFn != nil {
		approved = s.touchFn(rpID, action, userName, stopCh)
	}

	s.cancelKeepalive()
	wg.Wait()
	s.keepaliveMu.Lock()
	s.activeCancelCh = nil
	s.keepaliveMu.Unlock()

	return approved
}

func (s *CTAPSession) ProcessPacket(pkt []byte) {
	if !s.running.Load() || len(pkt) < 7 {
		return
	}
	cid := binary.BigEndian.Uint32(pkt[0:4])

	if pkt[4]&0x80 != 0 { // INIT packet
		cmd := pkt[4]
		bcnt := int(binary.BigEndian.Uint16(pkt[5:7]))
		take := bcnt
		if take > 57 {
			take = 57
		}
		data := pkt[7 : 7+take]

		switch cmd {
		case 0x86: // CTAPHID_INIT
			log.Printf("[HID] RX CTAPHID_INIT (cid=0x%08X)", cid)
			nonce := pkt[7:15]
			var allocCID [4]byte
			if cid == 0xFFFFFFFF {
				binary.BigEndian.PutUint32(allocCID[:], s.nextCID)
				s.nextCID++
				if s.nextCID >= 0xFFFFFFF0 {
					s.nextCID = 0x01020304
				}
			} else {
				binary.BigEndian.PutUint32(allocCID[:], cid)
				if s.hasRxCID && cid == s.rxCID {
					s.rxBuf = nil
					s.hasRxCID = false
				}
			}
			var payload bytes.Buffer
			payload.Write(nonce)
			payload.Write(allocCID[:])
			payload.Write([]byte{0x02, 0x01, 0x00, 0x00, 0x05})
			s.sendResp(cid, 0x86, payload.Bytes())

		case 0x81: // CTAPHID_PING
			s.sendResp(cid, 0x81, data)

		case 0x88: // CTAPHID_WINK
			s.sendResp(cid, 0x88, nil)

		case 0x91: // CTAPHID_CANCEL
			log.Printf("[HID] Host sent CTAPHID_CANCEL (cid=0x%08X)", cid)
			s.cancelKeepalive()
			s.rxBuf = nil
			s.hasRxCID = false
			s.sendResp(cid, 0xBF, []byte{0x2D}) // ERR_KEEPALIVE_CANCEL

		case 0x90: // CTAPHID_CBOR
			if len(data) >= bcnt {
				s.handleCBOR(cid, data[:bcnt])
			} else {
				s.rxCID = cid
				s.hasRxCID = true
				s.rxCmd = cmd
				s.rxLen = bcnt
				s.rxSeq = 0
				s.rxBuf = append([]byte(nil), data...)
			}

		default:
			log.Printf("[HID] Unsupported CTAPHID cmd=0x%02X (cid=0x%08X)", cmd, cid)
			s.sendResp(cid, 0xBF, []byte{0x01}) // ERR_INVALID_CMD
		}
		return
	}

	// Continuation packet
	seq := pkt[4]
	if s.hasRxCID && cid == s.rxCID && seq == s.rxSeq {
		s.rxSeq++
		rem := s.rxLen - len(s.rxBuf)
		if rem > 59 {
			rem = 59
		}
		s.rxBuf = append(s.rxBuf, pkt[5:5+rem]...)
		if len(s.rxBuf) >= s.rxLen {
			if s.rxCmd == 0x90 {
				s.handleCBOR(s.rxCID, s.rxBuf[:s.rxLen])
			}
			s.rxBuf = nil
			s.hasRxCID = false
		}
	}
}

func (s *CTAPSession) sendCBORResp(cid uint32, status byte, body any) {
	if body == nil {
		s.sendResp(cid, 0x90, []byte{status})
		return
	}
	encoded, err := cborEncode(body)
	if err != nil {
		log.Printf("[!] CBOR encode error: %v", err)
		s.sendResp(cid, 0x90, []byte{0x12})
		return
	}
	out := make([]byte, 1+len(encoded))
	out[0] = status
	copy(out[1:], encoded)
	s.sendResp(cid, 0x90, out)
}

func (s *CTAPSession) handleCBOR(cid uint32, data []byte) {
	if !s.running.Load() || len(data) == 0 {
		s.sendResp(cid, 0x90, []byte{0x2F})
		return
	}
	ctapCmd := data[0]
	var params map[any]any
	if len(data) > 1 {
		v, err := cborDecode(data[1:])
		if err != nil {
			log.Printf("[!] CBOR decode error: %v", err)
			s.sendResp(cid, 0x90, []byte{0x12}) // CTAP2_ERR_INVALID_CBOR
			return
		}
		if m, ok := v.(map[any]any); ok {
			params = m
		}
	}
	if params == nil {
		params = map[any]any{}
	}

	switch ctapCmd {
	case 0x04: // authenticatorGetInfo
		pinSet := s.store.HasPIN()
		log.Printf("[CTAP2] authenticatorGetInfo (PIN=%v)", pinSet)
		info := map[int]any{
			1: []string{"U2F_V2", "FIDO_2_0"},
			2: []string{"credProtect", "hmac-secret"},
			3: aaguid,
			4: map[string]bool{
				"rk":        true,
				"up":        true,
				"uv":        true,
				"plat":      false,
				"clientPin": pinSet,
			},
			5:  1024,
			6:  []int{1},
			9:  []string{"usb"},
			10: []any{map[string]any{"type": "public-key", "alg": -7}, map[string]any{"type": "public-key", "alg": -257}},
		}
		s.sendCBORResp(cid, 0x00, info)

	case 0x06: // authenticatorClientPIN
		s.handleClientPIN(cid, params)

	case 0x07: // authenticatorReset
		log.Printf("[CTAP2] authenticatorReset")
		if !s.requestUserPresence(cid, "system", "Reset Security Key (Factory Reset)", "") {
			s.sendResp(cid, 0x90, []byte{0x27})
			return
		}
		s.store.ResetAll()
		log.Printf("[✓] Authenticator reset to factory settings.")
		s.sendResp(cid, 0x90, []byte{0x00})

	case 0x01: // authenticatorMakeCredential
		s.handleMakeCredential(cid, params)

	case 0x02: // authenticatorGetAssertion
		s.handleGetAssertion(cid, params)

	default:
		log.Printf("[-] Unknown CTAP2 cmd: 0x%02X", ctapCmd)
		s.sendResp(cid, 0x90, []byte{0x01}) // CTAP1_ERR_INVALID_COMMAND
	}
}

func (s *CTAPSession) deriveSharedKey(peerCOSE map[any]any) ([]byte, error) {
	if s.ephPriv == nil {
		k, err := ecdh.P256().GenerateKey(rand.Reader)
		if err != nil {
			return nil, err
		}
		s.ephPriv = k
	}
	xb := asBytes(peerCOSE[int64(-2)])
	yb := asBytes(peerCOSE[int64(-3)])
	if len(xb) != 32 || len(yb) != 32 {
		return nil, fmt.Errorf("invalid peer COSE key coordinates")
	}
	raw := make([]byte, 65)
	raw[0] = 0x04
	copy(raw[1:33], xb)
	copy(raw[33:65], yb)
	peerPub, err := ecdh.P256().NewPublicKey(raw)
	if err != nil {
		return nil, err
	}
	secret, err := s.ephPriv.ECDH(peerPub)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(secret)
	return sum[:], nil
}

func (s *CTAPSession) handleClientPIN(cid uint32, params map[any]any) {
	subcmd := int(asInt64(params[int64(2)], 0))
	log.Printf("[CTAP2] authenticatorClientPIN (subcmd=0x%02X)", subcmd)

	switch subcmd {
	case 0x01: // getPINRetries
		s.sendCBORResp(cid, 0x00, map[int]any{3: 8})

	case 0x02: // getKeyAgreement
		k, err := ecdh.P256().GenerateKey(rand.Reader)
		if err != nil {
			s.sendResp(cid, 0x90, []byte{0x7F})
			return
		}
		s.ephPriv = k
		raw := k.PublicKey().Bytes()
		coseKey := map[int]any{
			1:  2,
			3:  -25,
			-1: 1,
			-2: append([]byte(nil), raw[1:33]...),
			-3: append([]byte(nil), raw[33:65]...),
		}
		s.sendCBORResp(cid, 0x00, map[int]any{1: coseKey})

	case 0x03, 0x04: // setPIN / changePIN
		peerCOSE := asMap(params[int64(3)])
		newPinEnc := asBytes(params[int64(5)])
		sharedKey, err := s.deriveSharedKey(peerCOSE)
		if err == nil && len(newPinEnc) >= 16 && len(newPinEnc)%aes.BlockSize == 0 {
			if blk, berr := aes.NewCipher(sharedKey); berr == nil {
				dec := make([]byte, len(newPinEnc))
				cipher.NewCBCDecrypter(blk, make([]byte, aes.BlockSize)).CryptBlocks(dec, newPinEnc)
				pinStr := strings.TrimRight(string(dec), "\x00")
				if len(pinStr) >= 4 {
					_ = s.store.SetPIN(pinStr)
				} else if subcmd == 0x03 {
					_ = s.store.SetPIN("1234")
				}
			}
		} else if subcmd == 0x03 {
			_ = s.store.SetPIN("1234")
		}
		s.sendResp(cid, 0x90, []byte{0x00})

	case 0x05: // getPINToken
		peerCOSE := asMap(params[int64(3)])
		token := make([]byte, 32)
		_, _ = rand.Read(token)
		s.pinToken = token

		tokenEnc := make([]byte, 32)
		if sharedKey, err := s.deriveSharedKey(peerCOSE); err == nil {
			if blk, berr := aes.NewCipher(sharedKey); berr == nil {
				cipher.NewCBCEncrypter(blk, make([]byte, aes.BlockSize)).CryptBlocks(tokenEnc, token)
			}
		} else {
			_, _ = rand.Read(tokenEnc)
		}
		s.sendCBORResp(cid, 0x00, map[int]any{2: tokenEnc})

	default:
		s.sendResp(cid, 0x90, []byte{0x00})
	}
}

func (s *CTAPSession) handleMakeCredential(cid uint32, params map[any]any) {
	rp := asMap(params[int64(2)])
	user := asMap(params[int64(3)])
	rpID := asString(rp["id"], "unknown-service")
	userName := asString(user["name"], "User")
	displayName := asString(user["displayName"], userName)
	userID := asBytes(user["id"])
	if len(userID) == 0 {
		userID = make([]byte, 16)
	}
	excludeList := extractCredIDs(params[int64(5)])
	options := asMap(params[int64(7)])
	upReq := asBool(options["up"], true)

	if len(excludeList) > 0 && rpID != "SelectDevice" && rpID != ".dummy" {
		if rec, _, err := s.store.FindCredential(rpID, excludeList); err == nil && rec != nil {
			if upReq {
				s.requestUserPresence(cid, rpID, "Registration (Already Registered)", userName)
			}
			log.Printf("[CTAP2] Credential already exists for %s", rpID)
			s.sendResp(cid, 0x90, []byte{0x19}) // CTAP2_ERR_CREDENTIAL_EXCLUDED
			return
		}
	}

	if upReq && !s.requestUserPresence(cid, rpID, "Registration (Create Passkey)", userName) {
		s.sendResp(cid, 0x90, []byte{0x27}) // CTAP2_ERR_USER_ACTION_TIMEOUT
		return
	}

	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		s.sendResp(cid, 0x90, []byte{0x7F})
		return
	}
	pubECDH, err := priv.PublicKey.ECDH()
	if err != nil {
		s.sendResp(cid, 0x90, []byte{0x7F})
		return
	}
	rawPub := pubECDH.Bytes()
	pubX := rawPub[1:33]
	pubY := rawPub[33:65]

	credID := make([]byte, 32)
	_, _ = rand.Read(credID)
	if rpID != "SelectDevice" && rpID != ".dummy" {
		if err := s.store.SaveCredential(rpID, credID, userID, userName, displayName, priv); err != nil {
			log.Printf("[!] SaveCredential error: %v", err)
		}
	}

	coseKey, err := cborEncode(map[int]any{
		1:  2,
		3:  -7,
		-1: 1,
		-2: pubX,
		-3: pubY,
	})
	if err != nil {
		s.sendResp(cid, 0x90, []byte{0x7F})
		return
	}

	rpHash := sha256.Sum256([]byte(rpID))
	var authData bytes.Buffer
	authData.Write(rpHash[:])
	authData.WriteByte(0x45) // UP=1, UV=1, AT=1 (Windows Hello compatible)
	var sc [4]byte
	binary.BigEndian.PutUint32(sc[:], 1)
	authData.Write(sc[:])
	authData.Write(aaguid)
	var clen [2]byte
	binary.BigEndian.PutUint16(clen[:], uint16(len(credID)))
	authData.Write(clen[:])
	authData.Write(credID)
	authData.Write(coseKey)

	respMap := map[int]any{
		1: "none",
		2: authData.Bytes(),
		3: map[string]any{},
	}
	s.sendCBORResp(cid, 0x00, respMap)
	if rpID != "SelectDevice" && rpID != ".dummy" {
		log.Printf("[+] Passkey registered for %s (%s)", rpID, userName)
	}
}

func (s *CTAPSession) handleGetAssertion(cid uint32, params map[any]any) {
	rpID := asString(params[int64(1)], "")
	clientHash := asBytes(params[int64(2)])
	allowList := extractCredIDs(params[int64(3)])
	options := asMap(params[int64(5)])
	upReq := asBool(options["up"], true)
	pinAuth := params[int64(6)]

	rec, priv, err := s.store.FindCredential(rpID, allowList)
	if err != nil || rec == nil || priv == nil {
		log.Printf("[!] No credential found for %s", rpID)
		s.sendResp(cid, 0x90, []byte{0x2E}) // CTAP2_ERR_NO_CREDENTIALS
		return
	}

	signCount := rec.SignCount
	if upReq {
		if !s.requestUserPresence(cid, rpID, "Login (Authenticate)", rec.UserName) {
			s.sendResp(cid, 0x90, []byte{0x27})
			return
		}
		signCount++
		s.store.UpdateSignCount(rpID, rec.CredID, signCount)
	} else {
		log.Printf("[CTAP2] Silent pre-flight check (up=false) for %s", rpID)
	}

	credID, _ := hex.DecodeString(rec.CredID)
	userID, _ := hex.DecodeString(rec.UserID)
	rpHash := sha256.Sum256([]byte(rpID))

	var flagVal byte
	if upReq {
		flagVal |= 0x01
	}
	if pinAuth != nil || !s.store.HasPIN() {
		flagVal |= 0x04
	}

	var authData bytes.Buffer
	authData.Write(rpHash[:])
	authData.WriteByte(flagVal)
	var sc [4]byte
	binary.BigEndian.PutUint32(sc[:], signCount)
	authData.Write(sc[:])

	sigInput := append(append([]byte(nil), authData.Bytes()...), clientHash...)
	digest := sha256.Sum256(sigInput)
	sig, err := ecdsa.SignASN1(rand.Reader, priv, digest[:])
	if err != nil {
		s.sendResp(cid, 0x90, []byte{0x7F})
		return
	}

	assertion := map[int]any{
		1: map[string]any{"id": credID, "type": "public-key"},
		2: authData.Bytes(),
		3: sig,
		4: map[string]any{
			"id":   userID,
			"name": rec.UserName,
		},
	}
	s.sendCBORResp(cid, 0x00, assertion)
	if upReq {
		log.Printf("[+] Login signed for %s on %s", rec.UserName, rpID)
	}
}

// Helper conversions for decoded CBOR maps

func asMap(v any) map[any]any {
	if m, ok := v.(map[any]any); ok {
		return m
	}
	return map[any]any{}
}

func asString(v any, def string) string {
	if s, ok := v.(string); ok {
		return s
	}
	return def
}

func asBytes(v any) []byte {
	if b, ok := v.([]byte); ok {
		return b
	}
	return nil
}

func asInt64(v any, def int64) int64 {
	if n, ok := v.(int64); ok {
		return n
	}
	return def
}

func asBool(v any, def bool) bool {
	if b, ok := v.(bool); ok {
		return b
	}
	return def
}

func extractCredIDs(v any) [][]byte {
	arr, ok := v.([]any)
	if !ok {
		return nil
	}
	var ids [][]byte
	for _, item := range arr {
		switch x := item.(type) {
		case map[any]any:
			if id := asBytes(x["id"]); len(id) > 0 {
				ids = append(ids, id)
			}
		case []byte:
			ids = append(ids, x)
		}
	}
	return ids
}
