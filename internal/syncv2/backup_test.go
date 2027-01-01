package syncv2

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"testing"
)

func TestBackup(t *testing.T) {
	t.Run("user restores five domains on a fresh device and detects a changed byte", func(t *testing.T) {
		// Given a backup with credentials and public records
		domains := map[Domain]json.RawMessage{}
		for _, d := range []Domain{DomainPlayback, DomainSettings, DomainLibrary, DomainSecrets, DomainPluginsReview} {
			domains[d] = json.RawMessage(`{"value":"private-test-marker"}`)
		}
		for _, key := range []BackupKeyMaterial{{RecoveryKey: bytes.Repeat([]byte{7}, 32)}, {Passphrase: "备份🔑"}} {
			// When restoring with either supported key type
			b, err := ExportBackup(t.Context(), BackupOptions{KeyMaterial: key, Iterations: 1000}, domains)
			if err != nil {
				t.Fatal(err)
			}
			if bytes.Contains(b, []byte("private-test-marker")) {
				t.Fatal("record leaked")
			}
			a, err := ImportBackup(t.Context(), b, key)
			if err != nil {
				t.Fatal(err)
			}
			// Then the data is identical, and wrong keys and changed bytes fail
			for d, p := range domains {
				if !bytes.Equal(a.Domains[d], p) {
					t.Fatal(d)
				}
			}
			wrong := BackupKeyMaterial{RecoveryKey: make([]byte, 32)}
			if key.Passphrase != "" {
				wrong = BackupKeyMaterial{Passphrase: "wrong"}
			}
			if _, err := ImportBackup(t.Context(), b, wrong); err == nil {
				t.Fatal("wrong key accepted")
			}
			for _, i := range []int{0, 15, len(b) / 2, len(b) - 4} {
				b[i] ^= 1
				if _, err := ImportBackup(t.Context(), b, key); err == nil {
					t.Fatal("corruption accepted at", i)
				}
				b[i] ^= 1
			}
			if _, err := ImportBackup(t.Context(), append(b, ' '), key); err == nil {
				t.Fatal("trailing byte accepted")
			}
		}
	})
}

func TestBackupPolicy(t *testing.T) {
	t.Run("user cannot create an unencrypted backup or accept removed domains", func(t *testing.T) {
		// Given valid records with no key or conflicting key material
		domains := map[Domain]json.RawMessage{DomainLibrary: json.RawMessage("[]"), DomainSecrets: json.RawMessage("{}")}
		for _, key := range []BackupKeyMaterial{{}, {Passphrase: "a", RecoveryKey: make([]byte, 32)}, {RecoveryKey: make([]byte, 31)}} {
			if _, err := ExportBackup(t.Context(), BackupOptions{KeyMaterial: key}, domains); err == nil {
				t.Fatal("ambiguous or missing key accepted")
			}
		}
		// When a complete backup is edited into a smaller but syntactically valid file
		key := BackupKeyMaterial{RecoveryKey: make([]byte, 32)}
		data, err := ExportBackup(t.Context(), BackupOptions{KeyMaterial: key}, domains)
		if err != nil {
			t.Fatal(err)
		}
		var f backupFile
		if err := json.Unmarshal(data, &f); err != nil {
			t.Fatal(err)
		}
		f.Envelopes = f.Envelopes[:1]
		changed, err := json.Marshal(f)
		if err != nil {
			t.Fatal(err)
		}
		// Then authentication covers domain membership and the KDF header
		if _, err := ImportBackup(t.Context(), changed, key); err == nil {
			t.Fatal("accepted missing domain")
		}
		f.KDF.Algorithm = KDFPBKDF2
		f.KDF.Iterations = 1 << 30
		changed, err = json.Marshal(f)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := ImportBackup(t.Context(), changed, BackupKeyMaterial{Passphrase: "a"}); err == nil {
			t.Fatal("accepted unbounded work factor")
		}
	})
}

func TestBackupInput(t *testing.T) {
	t.Run("user rejects invalid exports and can cancel before expensive key derivation", func(t *testing.T) {
		// Given an encrypted export with a pending cancellation
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		opts := BackupOptions{KeyMaterial: BackupKeyMaterial{Passphrase: "backup"}}
		good := map[Domain]json.RawMessage{DomainSettings: json.RawMessage("{}")}
		// When an export has no domains, malformed JSON or an invalid KDF configuration
		for _, v := range []map[Domain]json.RawMessage{nil, {"unknown": json.RawMessage("{}")}, {DomainSecrets: json.RawMessage("not JSON")}} {
			if _, err := ExportBackup(t.Context(), opts, v); err == nil {
				t.Fatal("invalid projection exported")
			}
		}
		if _, err := ExportBackup(ctx, opts, good); !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		if _, err := ImportBackup(ctx, nil, opts.KeyMaterial); !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		// Then a valid passphrase backup uses the full production work factor and a fresh salt
		file, err := ExportBackup(t.Context(), opts, good)
		if err != nil {
			t.Fatal(err)
		}
		var f backupFile
		if err := json.Unmarshal(file, &f); err != nil || f.KDF.Iterations != 600000 || f.KDF.Algorithm != "pbkdf2-sha256" || len(f.KDF.SaltB64) != 24 {
			t.Fatal(f.KDF, err)
		}
		if _, err := ImportBackup(t.Context(), file, BackupKeyMaterial{RecoveryKey: make([]byte, 32)}); err == nil {
			t.Fatal("accepted wrong KDF")
		}
		for _, kdf := range []KDFParams{{Algorithm: "unknown", SaltB64: f.KDF.SaltB64}, {Algorithm: KDFPBKDF2, SaltB64: "invalid"}, {Algorithm: KDFPBKDF2, SaltB64: f.KDF.SaltB64, Iterations: -1}} {
			f.KDF = kdf
			bad, err := json.Marshal(f)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := ImportBackup(t.Context(), bad, opts.KeyMaterial); err == nil {
				t.Fatal("malformed KDF accepted")
			}
		}
	})
}
