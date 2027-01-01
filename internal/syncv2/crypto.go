package syncv2

import (
	"bytes"
	"compress/zlib"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math"
	"strings"
	"unicode/utf8"

	"golang.org/x/crypto/hkdf"
	"golang.org/x/crypto/pbkdf2"
)

const (
	DefaultPBKDF2Iterations = 600000
	CompZlib                = "zlib"
	CompNone                = "none"
	EncAES256GCMHKDF        = "aes-256-gcm-hkdf"
	EncNone                 = "none"
	CompressionThreshold    = 4096
	maxPlaintext            = 256 << 20
)

var (
	ErrInvalidKey      = errors.New("syncv2: invalid key material")
	ErrInvalidEnvelope = errors.New("syncv2: invalid envelope")
	recoveryEncoding   = base32.StdEncoding.WithPadding(base32.NoPadding)
)

type KeySet struct {
	EncKey       []byte `json:"-"`
	SecretsKey   []byte `json:"-"`
	MetaKey      []byte `json:"-"`
	vaultSaltB64 string // public KDF metadata for initializing new vaults
}

type Envelope struct {
	V       int    `json:"v"`
	VaultID string `json:"vault_id"`
	Domain  Domain `json:"domain"`
	Kind    string `json:"kind"`
	ID      string `json:"id"`
	Enc     string `json:"enc"`
	Comp    string `json:"comp"`
	Salt    string `json:"salt,omitempty"`
	Nonce   string `json:"nonce,omitempty"`
	CT      string `json:"ct"`
	SHA256  string `json:"sha256,omitempty"`
}

func GenerateRecoveryKey() ([]byte, error) {
	key := make([]byte, 32)
	_, err := io.ReadFull(rand.Reader, key)
	return key, err
}

func FormatRecoveryKey(key []byte) string {
	if len(key) != 32 {
		return ""
	}
	s := recoveryEncoding.EncodeToString(key)
	var b strings.Builder
	for i := 0; i < len(s); i += 4 {
		if i > 0 {
			b.WriteByte('-')
		}
		b.WriteString(s[i : i+4])
	}
	return b.String()
}

func ParseRecoveryKey(value string) ([]byte, error) {
	s := strings.ToUpper(strings.TrimSpace(value))
	raw := strings.ReplaceAll(s, "-", "")
	if len(raw) != 52 {
		return nil, ErrInvalidKey
	}
	key, err := recoveryEncoding.DecodeString(raw)
	if err != nil || len(key) != 32 || recoveryEncoding.EncodeToString(key) != raw || (raw != s && s != FormatRecoveryKey(key)) {
		return nil, ErrInvalidKey
	}
	return key, nil
}

func DeriveMasterKeyFromPassphrase(passphrase string, salt []byte, iterations int) ([]byte, error) {
	if passphrase == "" || len(salt) != 16 || iterations < 1 {
		return nil, ErrInvalidKey
	}
	return pbkdf2.Key([]byte(passphrase), salt, iterations, 32, sha256.New), nil
}

func expand(key, salt, info []byte) ([]byte, error) {
	v := make([]byte, 32)
	_, err := io.ReadFull(hkdf.New(sha256.New, key, salt, info), v)
	return v, err
}

func DeriveSubkeys(masterKey, vaultSalt []byte) (KeySet, error) {
	if len(masterKey) != 32 || len(vaultSalt) != 16 {
		return KeySet{}, ErrInvalidKey
	}
	k := KeySet{vaultSaltB64: encode64(vaultSalt)}
	var err error
	if k.EncKey, err = expand(masterKey, vaultSalt, []byte("beeplayer-sync-v2-enc")); err != nil {
		return KeySet{}, err
	}
	if k.SecretsKey, err = expand(masterKey, vaultSalt, []byte("beeplayer-sync-v2-secrets")); err != nil {
		return KeySet{}, err
	}
	k.MetaKey, err = expand(masterKey, vaultSalt, []byte("beeplayer-sync-v2-meta"))
	return k, err
}

func validPart(s string) bool {
	return s != "" && !strings.ContainsAny(s, "|\x00") && utf8.ValidString(s)
}

func (e Envelope) AAD() []byte {
	return []byte("beeplayer-sync-v2|" + e.VaultID + "|" + string(e.Domain) + "|" + e.Kind + "|" + e.ID)
}

func (e Envelope) validHeader() bool {
	return e.V == 2 && e.Domain.Valid() && validPart(e.VaultID) && validPart(e.Kind) && validPart(e.ID)
}

func (e Envelope) aead(k *KeySet, salt []byte) (cipher.AEAD, error) {
	if k == nil {
		return nil, ErrEncryptionRequired
	}
	sub := k.EncKey
	if e.Domain == DomainSecrets {
		sub = k.SecretsKey
	} else if e.Kind == "metadata" || e.Kind == "backup_header" {
		sub = k.MetaKey
	}
	if len(sub) != 32 {
		return nil, ErrInvalidKey
	}
	key, err := expand(sub, salt, e.AAD())
	if err != nil {
		return nil, err
	}
	defer clear(key)
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func compressPayload(raw []byte) ([]byte, error) {
	var buf bytes.Buffer
	w := zlib.NewWriter(&buf)
	if _, err := w.Write(raw); err != nil {
		return nil, err
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func decompressPayload(encoded []byte) ([]byte, error) {
	r := bytes.NewReader(encoded)
	z, err := zlib.NewReader(r)
	if err != nil {
		return nil, ErrInvalidEnvelope
	}
	defer z.Close()
	raw, err := io.ReadAll(io.LimitReader(z, maxPlaintext+1))
	if err != nil || r.Len() != 0 || len(raw) > maxPlaintext {
		return nil, ErrInvalidEnvelope
	}
	return raw, nil
}

func padSecret(b []byte) ([]byte, error) {
	if len(b) > math.MaxUint16 {
		return nil, fmt.Errorf("%w: secrets payload exceeds uint16 length", ErrInvalidEnvelope)
	}
	out := make([]byte, (len(b)+2+255)/256*256)
	binary.BigEndian.PutUint16(out, uint16(len(b)))
	copy(out[2:], b)
	return out, nil
}

func unpadSecret(b []byte) ([]byte, error) {
	if len(b) == 0 || len(b)%256 != 0 {
		return nil, ErrInvalidEnvelope
	}
	end := int(binary.BigEndian.Uint16(b)) + 2
	if end > len(b) || len(b)-end >= 256 {
		return nil, ErrInvalidEnvelope
	}
	for _, x := range b[end:] {
		if x != 0 {
			return nil, ErrInvalidEnvelope
		}
	}
	return b[2:end:end], nil
}

func encode64(b []byte) string { return base64.StdEncoding.EncodeToString(b) }
func decode64(s string, size int) ([]byte, error) {
	if (size >= 0 && len(s) != base64.StdEncoding.EncodedLen(size)) || strings.ContainsAny(s, "\r\n") {
		return nil, ErrInvalidEnvelope
	}
	b, err := base64.StdEncoding.Strict().DecodeString(s)
	if err != nil || size >= 0 && len(b) != size {
		return nil, ErrInvalidEnvelope
	}
	return b, nil
}

func checksum(p []byte) string { s := sha256.Sum256(p); return hex.EncodeToString(s[:]) }
func (e Envelope) compression(n int) string {
	// The cold path always produces one zlib asset, even for an empty source.
	if n >= CompressionThreshold || e.Kind == KindCheckpoint && e.Domain == DomainLibrary {
		return CompZlib
	}
	return CompNone
}

// SealEnvelope uses nil keys only for a vault with E2EE disabled.
func SealEnvelope(keys *KeySet, vaultID string, domain Domain, kind, id string, plaintext []byte) (Envelope, error) {
	return SealEnvelopeWithRandom(keys, vaultID, domain, kind, id, plaintext, rand.Reader)
}

// SealEnvelopeWithRandom reads 16 bytes of salt followed by 12 bytes of nonce.
// Only test vector generators should supply a deterministic reader.
func SealEnvelopeWithRandom(keys *KeySet, vaultID string, domain Domain, kind, id string, plaintext []byte, random io.Reader) (Envelope, error) {
	e := Envelope{V: 2, VaultID: vaultID, Domain: domain, Kind: kind, ID: id, Enc: EncAES256GCMHKDF}
	if !e.validHeader() || len(plaintext) > maxPlaintext {
		return Envelope{}, ErrInvalidEnvelope
	}
	if keys == nil && domain == DomainSecrets {
		return Envelope{}, ErrEncryptionRequired
	}
	e.Comp = e.compression(len(plaintext))
	b := plaintext
	var err error
	if e.Comp == CompZlib {
		b, err = compressPayload(b)
		if err != nil {
			return Envelope{}, err
		}
	}
	if keys == nil {
		e.Enc = EncNone
		e.CT = encode64(b)
		e.SHA256 = checksum(b)
		return e, nil
	}
	if domain == DomainSecrets {
		b, err = padSecret(b)
		if err != nil {
			return Envelope{}, err
		}
		defer clear(b)
	}
	if random == nil {
		return Envelope{}, ErrInvalidEnvelope
	}
	var material [28]byte
	if _, err = io.ReadFull(random, material[:]); err != nil {
		return Envelope{}, err
	}
	salt, nonce := material[:16], material[16:]
	gcm, err := e.aead(keys, salt)
	if err != nil {
		return Envelope{}, err
	}
	e.Salt, e.Nonce = encode64(salt), encode64(nonce)
	e.CT = encode64(gcm.Seal(nil, nonce, b, e.AAD()))
	return e, nil
}

// OpenEnvelope requires the configured vault mode on read as well as write.
func OpenEnvelope(keys *KeySet, e Envelope) ([]byte, error) {
	if !e.validHeader() || e.Comp != CompNone && e.Comp != CompZlib {
		return nil, ErrInvalidEnvelope
	}
	if e.Enc == EncNone && (keys != nil || e.Domain == DomainSecrets) {
		return nil, ErrEncryptionRequired
	}
	b, err := decode64(e.CT, -1)
	if err != nil {
		return nil, err
	}
	switch e.Enc {
	case EncNone:
		if e.Salt != "" || e.Nonce != "" || e.SHA256 != checksum(b) {
			return nil, ErrInvalidEnvelope
		}
	case EncAES256GCMHKDF:
		if e.SHA256 != "" {
			return nil, ErrInvalidEnvelope
		}
		salt, err := decode64(e.Salt, 16)
		if err != nil {
			return nil, err
		}
		nonce, err := decode64(e.Nonce, 12)
		if err != nil {
			return nil, err
		}
		aead, err := e.aead(keys, salt)
		if err != nil {
			return nil, err
		}
		b, err = aead.Open(nil, nonce, b, e.AAD())
		if err != nil {
			return nil, fmt.Errorf("%w: authentication failed", ErrInvalidEnvelope)
		}
		if e.Domain == DomainSecrets {
			b, err = unpadSecret(b)
			if err != nil {
				return nil, err
			}
		}
	default:
		return nil, ErrInvalidEnvelope
	}
	if e.Comp == CompZlib {
		b, err = decompressPayload(b)
		if err != nil {
			return nil, err
		}
	}
	if len(b) > maxPlaintext || e.Comp != e.compression(len(b)) {
		return nil, ErrInvalidEnvelope
	}
	return b, nil
}
