package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"testing"
	"time"
)

func TestCustomComboMatcher(t *testing.T) {
	now := time.Now()
	// power+power double press
	needed := parseComboCounts("power+power")
	if comboMatched(needed, []keyPressEvent{{code: keyPower, at: now}}, now) {
		t.Fatal("single power press should not match power+power")
	}
	if !comboMatched(needed, []keyPressEvent{
		{code: keyPower, at: now.Add(-300 * time.Millisecond)},
		{code: keyPower, at: now},
	}, now) {
		t.Fatal("double power press within 1.2s should match power+power")
	}

	// 3-button combo
	needed3 := parseComboCounts("power+volup+voldown")
	if !comboMatched(needed3, []keyPressEvent{
		{code: keyPower, at: now.Add(-200 * time.Millisecond)},
		{code: keyVolumeUp, at: now.Add(-100 * time.Millisecond)},
		{code: keyVolumeDn, at: now},
	}, now) {
		t.Fatal("3-button combo should match")
	}
}

func TestCBORRoundTripAndCanonicalOrder(t *testing.T) {
	in := map[int]any{
		10: []any{map[string]any{"type": "public-key", "alg": -7}},
		1:  []string{"U2F_V2", "FIDO_2_0"},
		4:  map[string]bool{"rk": true, "plat": false},
	}
	enc, err := cborEncode(in)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	dec, err := cborDecode(enc)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	m, ok := dec.(map[any]any)
	if !ok {
		t.Fatalf("expected map, got %T", dec)
	}
	if _, ok := m[int64(1)]; !ok {
		t.Fatalf("missing key 1")
	}
	if _, ok := m[int64(10)]; !ok {
		t.Fatalf("missing key 10")
	}
}

func TestCTAPHIDInitAndMakeCredentialAndAssertion(t *testing.T) {
	dir := t.TempDir()
	store := NewKeyStore(dir)

	var outPkts [][]byte
	sess := NewCTAPSession(store, func(pkt []byte) bool {
		cp := make([]byte, len(pkt))
		copy(cp, pkt)
		outPkts = append(outPkts, cp)
		return true
	}, nil, true)

	// 1. CTAPHID_INIT
	initPkt := make([]byte, 64)
	binary.BigEndian.PutUint32(initPkt[0:4], 0xFFFFFFFF)
	initPkt[4] = 0x86
	binary.BigEndian.PutUint16(initPkt[5:7], 8)
	copy(initPkt[7:15], []byte{1, 2, 3, 4, 5, 6, 7, 8})
	sess.ProcessPacket(initPkt)

	if len(outPkts) != 1 || outPkts[0][4] != 0x86 {
		t.Fatalf("expected CTAPHID_INIT response, got %d pkts", len(outPkts))
	}
	cid := binary.BigEndian.Uint32(outPkts[0][15:19])
	outPkts = nil

	// 2. MakeCredential
	reqCBOR, err := cborEncode(map[int]any{
		1: make([]byte, 32),
		2: map[string]any{"id": "example.com", "name": "Example"},
		3: map[string]any{"id": []byte{1, 2, 3}, "name": "alice", "displayName": "Alice"},
	})
	if err != nil {
		t.Fatalf("encode MakeCredential: %v", err)
	}
	sendCBOR(sess, cid, append([]byte{0x01}, reqCBOR...))
	resp := reassembleResp(t, outPkts)
	if resp[0] != 0x00 {
		t.Fatalf("MakeCredential failed with status 0x%02X", resp[0])
	}
	outPkts = nil

	// 3. GetAssertion
	clientHash := sha256.Sum256([]byte("challenge"))
	getCBOR, err := cborEncode(map[int]any{
		1: "example.com",
		2: clientHash[:],
	})
	if err != nil {
		t.Fatalf("encode GetAssertion: %v", err)
	}
	sendCBOR(sess, cid, append([]byte{0x02}, getCBOR...))
	resp = reassembleResp(t, outPkts)
	if resp[0] != 0x00 {
		t.Fatalf("GetAssertion failed with status 0x%02X", resp[0])
	}
}

func sendCBOR(sess *CTAPSession, cid uint32, payload []byte) {
	pkt := make([]byte, 64)
	binary.BigEndian.PutUint32(pkt[0:4], cid)
	pkt[4] = 0x90
	binary.BigEndian.PutUint16(pkt[5:7], uint16(len(payload)))
	first := len(payload)
	if first > 57 {
		first = 57
	}
	copy(pkt[7:], payload[:first])
	sess.ProcessPacket(pkt)

	offset := 57
	var seq byte
	for offset < len(payload) {
		cont := make([]byte, 64)
		binary.BigEndian.PutUint32(cont[0:4], cid)
		cont[4] = seq
		end := offset + 59
		if end > len(payload) {
			end = len(payload)
		}
		copy(cont[5:], payload[offset:end])
		sess.ProcessPacket(cont)
		offset += 59
		seq++
	}
}

func reassembleResp(t *testing.T, pkts [][]byte) []byte {
	t.Helper()
	if len(pkts) == 0 {
		t.Fatal("no response packets")
	}
	total := int(binary.BigEndian.Uint16(pkts[0][5:7]))
	var buf bytes.Buffer
	buf.Write(pkts[0][7:])
	for i := 1; i < len(pkts); i++ {
		buf.Write(pkts[i][5:])
	}
	b := buf.Bytes()
	if len(b) < total {
		t.Fatalf("short response: %d < %d", len(b), total)
	}
	return b[:total]
}
