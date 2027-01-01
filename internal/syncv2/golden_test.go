package syncv2

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"os"
	"testing"
)

// Regenerate deliberately with UPDATE_SYNC_V2_GOLDEN=1 go test -run TestGolden ./internal/syncv2.
// Binary inputs are padded standard base64. Only the PBKDF2 vector uses a
// passphrase. All subkeys and messages use the raw recovery key.
func TestGolden(t *testing.T) {
	t.Run("user opens the same vault on Go and Swift clients", func(t *testing.T) {
		// Given fixed binary inputs and independently checked PBKDF2 outputs
		master := make([]byte, 32)
		for i := range master {
			master[i] = byte(i)
		}
		salt := master[:16]
		pass := "BeePlayer-同步-v2"
		const formatted = "AAAQ-EAYE-AUDA-OCAJ-BIFQ-YDIO-B4IB-CEQT-CQKR-MFYY-DENB-WHA5-DYPQ"
		recovered, err := ParseRecoveryKey(formatted)
		if err != nil || !bytes.Equal(recovered, master) || FormatRecoveryKey(master) != formatted {
			t.Fatal("recovery key mismatch", err)
		}
		var pb []any
		for _, v := range []struct {
			n   int
			hex string
		}{{1000, "5e8c35f8dc58dbec326da443d39cf2f298262f8cc0f994d869c8c1e3bc18d8fc"}, {600000, "3b2338f284da9d2dade519341154da009ae4fcdac5e5e34cff164a83247beff2"}} {
			key, err := DeriveMasterKeyFromPassphrase(pass, salt, v.n)
			if err != nil || hex.EncodeToString(key) != v.hex {
				t.Fatal("PBKDF2", v.n, err)
			}
			pb = append(pb, map[string]any{"passphrase": pass, "salt_b64": encode64(salt), "iterations": v.n, "master_key_b64": encode64(key)})
		}
		keys, err := DeriveSubkeys(master, salt)
		if err != nil {
			t.Fatal(err)
		}
		const vault = "vlt_golden_v2"
		var stamps []any
		var prev HLC
		for i, v := range []HLC{{0, 0, "a"}, {1700000000000, 0, "mac-1"}, {1700000000000, 0, "tv_1"}, {1700000000000, 1, "mac-1"}, {1700000000001, 0, "a"}, {1700000000001, 65535, "a"}} {
			got, err := ParseHLC(v.String())
			if err != nil || got != v || i > 0 && (CompareHLC(prev, got) >= 0 || prev.String() >= got.String()) {
				t.Fatal(v, err)
			}
			prev = got
			stamps = append(stamps, map[string]any{"physical_ms": v.PhysicalMS, "logical": v.Logical, "node_id": v.NodeID, "encoded": v.String()})
		}
		// When encoding the small, compressed, and credential messages
		var messages []any
		for i, v := range []struct {
			d  Domain
			id string
			p  []byte
		}{
			{DomainPlayback, "batch_small", []byte(`{"position_sec":2530,"watched":false}`)},
			{DomainLibrary, "batch_large", bytes.Repeat([]byte("0123456789abcdef"), 256)},
			{DomainSecrets, "batch_secrets", []byte(`{"token":"test-only-secret"}`)},
		} {
			material := make([]byte, 28)
			for j := range material {
				material[j] = byte(32 + i*32 + j)
			}
			env, err := SealEnvelopeWithRandom(&keys, vault, v.d, KindDeltaBatch, v.id, v.p, bytes.NewReader(material))
			if err != nil {
				t.Fatal(err)
			}
			p, err := OpenEnvelope(&keys, env)
			if err != nil || !bytes.Equal(p, v.p) {
				t.Fatal(v.d, err)
			}
			// RFC 1950 streams from two conforming encoders may differ.
			// Pin the exact GCM input so Swift can test both stages separately.
			input := v.p
			if env.Comp == CompZlib {
				input, err = compressPayload(input)
				if err != nil {
					t.Fatal(err)
				}
			}
			if v.d == DomainSecrets {
				input, err = padSecret(input)
				if err != nil {
					t.Fatal(err)
				}
			}
			messages = append(messages, map[string]any{
				"vault_id": vault, "vault_salt_b64": encode64(salt),
				"domain": v.d, "kind": env.Kind, "id": v.id,
				"msg_salt_b64": encode64(material[:16]), "nonce_b64": encode64(material[16:]),
				"aad": string(env.AAD()), "plaintext_b64": encode64(v.p),
				"pre_encryption_b64": encode64(input), "envelope": env,
			})
		}
		// Then every byte must match the shared protocol fixture.
		doc := map[string]any{
			"version": 2, "hlc_ordered": stamps,
			"recovery_key": map[string]any{"raw_b64": encode64(master), "formatted": formatted},
			"pbkdf2":       pb,
			"hkdf": map[string]string{
				"master_key_b64": encode64(master), "vault_salt_b64": encode64(salt),
				"enc_key_b64": encode64(keys.EncKey), "secrets_key_b64": encode64(keys.SecretsKey), "meta_key_b64": encode64(keys.MetaKey),
			},
			"envelopes": messages,
		}
		data, err := json.MarshalIndent(doc, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		data = append(data, '\n')
		const file = "testdata/sync_v2_golden.json"
		if os.Getenv("UPDATE_SYNC_V2_GOLDEN") == "1" {
			if err := os.WriteFile(file, data, 0644); err != nil {
				t.Fatal(err)
			}
		}
		got, err := os.ReadFile(file)
		if err != nil || !bytes.Equal(got, data) {
			t.Fatal("protocol fixture mismatch", err)
		}
	})
}
