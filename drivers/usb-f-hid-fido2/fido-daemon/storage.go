package main

import (
	"crypto/ecdsa"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const defaultKeysDir = "/data/adb/fido_keys"

type pinRecord struct {
	Pin       string `json:"pin"`
	UpdatedAt string `json:"updated_at"`
}

type CredentialRecord struct {
	RPID            string `json:"rp_id"`
	CredID          string `json:"cred_id"`
	UserID          string `json:"user_id"`
	UserName        string `json:"user_name"`
	UserDisplayName string `json:"user_display_name"`
	PrivPEM         string `json:"priv_pem"`
	PubX            string `json:"pub_x"`
	PubY            string `json:"pub_y"`
	SignCount       uint32 `json:"sign_count"`
	CreatedAt       string `json:"created_at"`
}

func resolveKeysDir(override string) string {
	if override != "" {
		return override
	}
	return defaultKeysDir
}

type KeyStore struct {
	Dir string
}

func NewKeyStore(dir string) *KeyStore {
	return &KeyStore{Dir: resolveKeysDir(dir)}
}

func (s *KeyStore) Init() error {
	return os.MkdirAll(s.Dir, 0700)
}

func (s *KeyStore) pinPath() string {
	return filepath.Join(s.Dir, "pin.json")
}

func (s *KeyStore) GetPIN() string {
	b, err := os.ReadFile(s.pinPath())
	if err != nil {
		return ""
	}
	var rec pinRecord
	if err := json.Unmarshal(b, &rec); err != nil {
		return ""
	}
	return rec.Pin
}

func (s *KeyStore) HasPIN() bool {
	return s.GetPIN() != ""
}

func (s *KeyStore) SetPIN(pin string) error {
	if err := s.Init(); err != nil {
		return err
	}
	rec := pinRecord{
		Pin:       pin,
		UpdatedAt: time.Now().Format(time.RFC3339),
	}
	b, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	return os.WriteFile(s.pinPath(), b, 0600)
}

func (s *KeyStore) ResetPIN() {
	_ = os.Remove(s.pinPath())
}

func (s *KeyStore) ResetAll() {
	s.ResetPIN()
	entries, err := os.ReadDir(s.Dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.IsDir() {
			_ = os.RemoveAll(filepath.Join(s.Dir, e.Name()))
		}
	}
}

func (s *KeyStore) SaveCredential(rpID string, credID, userID []byte, userName, displayName string, priv *ecdsa.PrivateKey) error {
	rpDir := filepath.Join(s.Dir, rpID)
	if err := os.MkdirAll(rpDir, 0700); err != nil {
		return err
	}
	der, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		return err
	}
	pemBytes := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})

	pubBytes, err := priv.PublicKey.ECDH()
	if err != nil {
		return err
	}
	raw := pubBytes.Bytes() // 0x04 || X(32) || Y(32)
	if len(raw) != 65 {
		return errors.New("unexpected P-256 public key length")
	}

	credHex := hex.EncodeToString(credID)
	rec := CredentialRecord{
		RPID:            rpID,
		CredID:          credHex,
		UserID:          hex.EncodeToString(userID),
		UserName:        userName,
		UserDisplayName: displayName,
		PrivPEM:         string(pemBytes),
		PubX:            hex.EncodeToString(raw[1:33]),
		PubY:            hex.EncodeToString(raw[33:65]),
		SignCount:       1,
		CreatedAt:       time.Now().Format(time.RFC3339),
	}
	b, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(rpDir, credHex+".json"), b, 0600)
}

func (s *KeyStore) FindCredential(rpID string, allowIDs [][]byte) (*CredentialRecord, *ecdsa.PrivateKey, error) {
	rpDir := filepath.Join(s.Dir, rpID)
	entries, err := os.ReadDir(rpDir)
	if err != nil {
		return nil, nil, err
	}
	allowed := make(map[string]struct{}, len(allowIDs))
	for _, id := range allowIDs {
		allowed[hex.EncodeToString(id)] = struct{}{}
	}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".json") {
			continue
		}
		credHex := strings.TrimSuffix(name, ".json")
		if len(allowed) > 0 {
			if _, ok := allowed[credHex]; !ok {
				continue
			}
		}
		b, err := os.ReadFile(filepath.Join(rpDir, name))
		if err != nil {
			continue
		}
		var rec CredentialRecord
		if err := json.Unmarshal(b, &rec); err != nil {
			continue
		}
		block, _ := pem.Decode([]byte(rec.PrivPEM))
		if block == nil {
			continue
		}
		k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
		if err != nil {
			continue
		}
		ecKey, ok := k.(*ecdsa.PrivateKey)
		if !ok {
			continue
		}
		return &rec, ecKey, nil
	}
	return nil, nil, os.ErrNotExist
}

func (s *KeyStore) UpdateSignCount(rpID, credHex string, count uint32) {
	p := filepath.Join(s.Dir, rpID, credHex+".json")
	b, err := os.ReadFile(p)
	if err != nil {
		return
	}
	var rec CredentialRecord
	if err := json.Unmarshal(b, &rec); err != nil {
		return
	}
	rec.SignCount = count
	out, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return
	}
	_ = os.WriteFile(p, out, 0600)
}

func (s *KeyStore) ListCredentials() ([]CredentialRecord, error) {
	if err := s.Init(); err != nil {
		return nil, err
	}
	var creds []CredentialRecord
	rps, err := os.ReadDir(s.Dir)
	if err != nil {
		return nil, err
	}
	for _, rp := range rps {
		if !rp.IsDir() {
			continue
		}
		rpPath := filepath.Join(s.Dir, rp.Name())
		files, err := os.ReadDir(rpPath)
		if err != nil {
			continue
		}
		for _, f := range files {
			if !strings.HasSuffix(f.Name(), ".json") {
				continue
			}
			b, err := os.ReadFile(filepath.Join(rpPath, f.Name()))
			if err != nil {
				continue
			}
			var rec CredentialRecord
			if err := json.Unmarshal(b, &rec); err == nil {
				creds = append(creds, rec)
			}
		}
	}
	return creds, nil
}
