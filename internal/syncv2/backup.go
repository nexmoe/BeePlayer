package syncv2

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
)

const (
	BackupMagic         = "BEEBACKUP"
	BackupVersion       = 2
	KDFRecoveryKey      = "recovery-key"
	KDFPBKDF2           = "pbkdf2-sha256"
	maxBackupIterations = 10_000_000
)

var ErrInvalidBackup = errors.New("syncv2: invalid or unauthenticated backup")

// Supply exactly one. RecoveryKey is the raw result of ParseRecoveryKey.
type BackupKeyMaterial struct {
	RecoveryKey []byte `json:"-"`
	Passphrase  string `json:"-"`
}

type BackupOptions struct {
	KeyMaterial BackupKeyMaterial
	VaultID     string
	Iterations  int // zero selects DefaultPBKDF2Iterations
}

type BackupArchive struct {
	VaultID string
	KDF     KDFParams
	Domains map[Domain]json.RawMessage
}

// The MAC covers canonical JSON with mac omitted. Requiring exact encoding
// also detects whitespace, duplicate fields and reordering of valid envelopes.
type backupFile struct {
	Magic     string     `json:"magic"`
	Version   int        `json:"version"`
	VaultID   string     `json:"vault_id"`
	KDF       KDFParams  `json:"kdf"`
	Envelopes []Envelope `json:"envelopes"`
	MAC       string     `json:"mac,omitempty"`
}

func (f backupFile) signature(meta []byte) ([]byte, error) {
	f.MAC = ""
	data, err := json.Marshal(f)
	if err != nil {
		return nil, err
	}
	mac := hmac.New(sha256.New, meta)
	mac.Write(data)
	return mac.Sum(nil), nil
}

func backupKeys(kdf KDFParams, key BackupKeyMaterial) (KeySet, error) {
	salt, err := decode64(kdf.SaltB64, 16)
	if err != nil {
		return KeySet{}, ErrInvalidBackup
	}
	switch kdf.Algorithm {
	case KDFRecoveryKey:
		if kdf.Iterations != 0 || key.Passphrase != "" {
			return KeySet{}, ErrInvalidKey
		}
		return DeriveSubkeys(key.RecoveryKey, salt)
	case KDFPBKDF2:
		if len(key.RecoveryKey) != 0 || kdf.Iterations > maxBackupIterations {
			return KeySet{}, ErrInvalidKey
		}
		master, err := DeriveMasterKeyFromPassphrase(key.Passphrase, salt, kdf.Iterations)
		if err != nil {
			return KeySet{}, err
		}
		defer clear(master)
		return DeriveSubkeys(master, salt)
	default:
		return KeySet{}, ErrInvalidBackup
	}
}

func randomID(prefix string) (string, error) {
	var b [16]byte
	if _, err := io.ReadFull(rand.Reader, b[:]); err != nil {
		return "", err
	}
	return prefix + hex.EncodeToString(b[:]), nil
}

// ExportBackup encrypts a set of already projected JSON domain snapshots.
// It never writes key material or plaintext to a temporary file.
func ExportBackup(ctx context.Context, opts BackupOptions, domains map[Domain]json.RawMessage) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(domains) == 0 {
		return nil, ErrInvalidBackup
	}
	for d, p := range domains {
		if !d.Valid() || !json.Valid(p) {
			return nil, ErrInvalidRecord
		}
	}
	f := backupFile{Magic: BackupMagic, Version: BackupVersion, VaultID: opts.VaultID}
	var err error
	if f.VaultID == "" {
		f.VaultID, err = randomID("vlt_")
		if err != nil {
			return nil, err
		}
	}
	var salt [16]byte
	if _, err := io.ReadFull(rand.Reader, salt[:]); err != nil {
		return nil, err
	}
	f.KDF = KDFParams{Algorithm: KDFRecoveryKey, SaltB64: encode64(salt[:])}
	if opts.KeyMaterial.Passphrase != "" {
		f.KDF.Algorithm = KDFPBKDF2
		f.KDF.Iterations = opts.Iterations
		if f.KDF.Iterations == 0 {
			f.KDF.Iterations = DefaultPBKDF2Iterations
		}
	}
	keys, err := backupKeys(f.KDF, opts.KeyMaterial)
	if err != nil {
		return nil, err
	}
	for _, d := range allDomains {
		p, ok := domains[d]
		if !ok {
			continue
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		e, err := SealEnvelope(&keys, f.VaultID, d, "backup", string(d), p)
		if err != nil {
			return nil, err
		}
		f.Envelopes = append(f.Envelopes, e)
	}
	mac, err := f.signature(keys.MetaKey)
	if err != nil {
		return nil, err
	}
	f.MAC = encode64(mac)
	return json.Marshal(f)
}

func ImportBackup(ctx context.Context, data []byte, keyMaterial BackupKeyMaterial) (*BackupArchive, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var f backupFile
	if json.Unmarshal(data, &f) != nil || f.Magic != BackupMagic || f.Version != BackupVersion || !validPart(f.VaultID) || len(f.Envelopes) == 0 || len(f.Envelopes) > len(allDomains) {
		return nil, ErrInvalidBackup
	}
	canonical, err := json.Marshal(f)
	if err != nil || !bytes.Equal(canonical, data) {
		return nil, ErrInvalidBackup
	}
	provided, err := decode64(f.MAC, sha256.Size)
	if err != nil {
		return nil, ErrInvalidBackup
	}
	keys, err := backupKeys(f.KDF, keyMaterial)
	if err != nil {
		return nil, err
	}
	expected, err := f.signature(keys.MetaKey)
	if err != nil || !hmac.Equal(provided, expected) {
		return nil, ErrInvalidBackup
	}
	a := &BackupArchive{VaultID: f.VaultID, KDF: f.KDF, Domains: make(map[Domain]json.RawMessage)}
	for _, e := range f.Envelopes {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if e.VaultID != f.VaultID || e.Kind != "backup" || e.ID != string(e.Domain) || a.Domains[e.Domain] != nil || e.Enc != EncAES256GCMHKDF {
			return nil, ErrInvalidBackup
		}
		p, err := OpenEnvelope(&keys, e)
		if err != nil || !json.Valid(p) {
			return nil, ErrInvalidBackup
		}
		a.Domains[e.Domain] = p
	}
	return a, nil
}
