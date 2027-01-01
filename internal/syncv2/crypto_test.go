package syncv2

import (
	"bytes"
	"encoding/base64"
	"testing"
)

func TestEnvelope(t *testing.T) {
	t.Run("user opens compressed or padded data only with the original key", func(t *testing.T) {
		// Given a vault with both regular and credential records
		keys, err := DeriveSubkeys(make([]byte, 32), make([]byte, 16))
		if err != nil {
			t.Fatal(err)
		}
		wrong, err := DeriveSubkeys(bytes.Repeat([]byte{1}, 32), make([]byte, 16))
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range []Domain{DomainLibrary, DomainSecrets} {
			for _, n := range []int{0, 1, 254, 255, 4095, 4096, 8192} {
				// When sealing a payload near a padding or compression boundary
				p := bytes.Repeat([]byte("x"), n)
				env, err := SealEnvelope(&keys, "v", d, "delta_batch", "id", p)
				if err != nil {
					t.Fatal(err)
				}
				// Then the shape is predictable and the contents authenticate
				if (env.Comp == "zlib") != (n >= 4096) {
					t.Fatal(n, env.Comp)
				}
				ct, err := base64.StdEncoding.DecodeString(env.CT)
				if err != nil {
					t.Fatal(err)
				}
				if d == DomainSecrets && (len(ct)-16)%256 != 0 {
					t.Fatal("exposed secret length")
				}
				v, err := OpenEnvelope(&keys, env)
				if err != nil || !bytes.Equal(v, p) {
					t.Fatal(d, n, err)
				}
				if _, err := OpenEnvelope(&wrong, env); err == nil {
					t.Fatal("wrong key")
				}
				ct[0] ^= 1
				env.CT = base64.StdEncoding.EncodeToString(ct)
				if _, err := OpenEnvelope(&keys, env); err == nil {
					t.Fatal("tampering")
				}
			}
		}
	})
	t.Run("user cannot accidentally upload plaintext secrets or downgrade encryption", func(t *testing.T) {
		// Given a device with encryption off
		p := []byte("public")
		// When syncing a non-confidential record
		env, err := SealEnvelope(nil, "v", DomainPlayback, "delta_batch", "id", p)
		if err != nil {
			t.Fatal(err)
		}
		// Then a checksum is required and secrets always fail closed
		if v, err := OpenEnvelope(nil, env); err != nil || !bytes.Equal(v, p) || len(env.SHA256) != 64 {
			t.Fatal(env, err)
		}
		if _, err := OpenEnvelope(&KeySet{}, env); err == nil {
			t.Fatal("downgrade")
		}
		env.Domain = DomainSecrets
		if _, err := OpenEnvelope(nil, env); err == nil {
			t.Fatal("plaintext import")
		}
		if _, err := SealEnvelope(nil, "v", DomainSecrets, "delta_batch", "id", p); err == nil {
			t.Fatal("plaintext export")
		}
	})
}

func TestInvalidEnvelope(t *testing.T) {
	t.Run("user detects changed headers, noncanonical encodings and missing entropy", func(t *testing.T) {
		// Given an authenticated envelope
		keys, err := DeriveSubkeys(make([]byte, 32), make([]byte, 16))
		if err != nil {
			t.Fatal(err)
		}
		e, err := SealEnvelope(&keys, "vault", DomainSettings, "delta_batch", "batch", []byte("value"))
		if err != nil {
			t.Fatal(err)
		}
		// When any identifying field, algorithm or binary field changes
		for _, mutate := range []func(*Envelope){
			func(v *Envelope) { v.V++ }, func(v *Envelope) { v.VaultID += "2" }, func(v *Envelope) { v.ID += "2" }, func(v *Envelope) { v.Kind = "checkpoint" },
			func(v *Envelope) { v.Domain = DomainPlayback }, func(v *Envelope) { v.Domain = "unknown" }, func(v *Envelope) { v.Salt = v.Salt[:16] },
			func(v *Envelope) { v.Nonce = "" }, func(v *Envelope) { v.CT += "\n" }, func(v *Envelope) { v.Enc = EncNone }, func(v *Envelope) { v.Enc = "unknown" },
			func(v *Envelope) { v.SHA256 = "bad" }, func(v *Envelope) { v.Comp = "gzip" }, func(v *Envelope) { v.Comp = CompZlib },
		} {
			v := e
			mutate(&v)
			if _, err := OpenEnvelope(&keys, v); err == nil {
				t.Fatalf("accepted altered envelope: %+v", v)
			}
		}
		// Then only an authentic message made with valid inputs may be opened
		if _, err := OpenEnvelope(nil, e); err == nil {
			t.Fatal("missing key")
		}
		if _, err := SealEnvelopeWithRandom(&keys, "v", DomainPlayback, "k", "id", nil, bytes.NewReader(make([]byte, 27))); err == nil {
			t.Fatal("short nonce")
		}
		if _, err := SealEnvelope(&keys, "bad|vault", DomainPlayback, "k", "id", nil); err == nil {
			t.Fatal("ambiguous AAD")
		}
		if _, err := SealEnvelope(&KeySet{}, "v", DomainPlayback, "k", "id", nil); err == nil {
			t.Fatal("empty subkey")
		}
		plain, err := SealEnvelope(nil, "v", DomainLibrary, "delta_batch", "id", bytes.Repeat([]byte{4}, 4096))
		if err != nil {
			t.Fatal(err)
		}
		plain.SHA256 = ""
		if _, err := OpenEnvelope(nil, plain); err == nil {
			t.Fatal("missing checksum")
		}
	})
	t.Run("user can transcribe recovery keys without accepting invalid characters or padding", func(t *testing.T) {
		// Given a fresh 256-bit recovery key
		k, err := GenerateRecoveryKey()
		if err != nil {
			t.Fatal(err)
		}
		// When the user copies its grouped text
		text := FormatRecoveryKey(k)
		got, err := ParseRecoveryKey(text)
		// Then every byte is recovered and damaged forms are rejected
		if err != nil || len(text) != 64 || !bytes.Equal(k, got) {
			t.Fatal(text, err)
		}
		for _, bad := range []string{"", text + "=", text[1:], text + "-", text[:63] + "B"} {
			if _, err := ParseRecoveryKey(bad); err == nil {
				t.Fatal(bad)
			}
		}
		if FormatRecoveryKey(k[:31]) != "" {
			t.Fatal("short recovery key")
		}
		if _, err := DeriveSubkeys(k, make([]byte, 15)); err == nil {
			t.Fatal("invalid salt")
		}
		if _, err := DeriveMasterKeyFromPassphrase("x", make([]byte, 16), 0); err == nil {
			t.Fatal("zero iterations")
		}
	})
}
