package vfs

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

func TestSFTPPasswordEncryptedKeyAndPinnedHost(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "film.mkv"), []byte("movie bytes"), 0600); err != nil {
		t.Fatal(err)
	}
	newSigner := func() (ssh.Signer, ed25519.PrivateKey) {
		t.Helper()
		_, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		signer, err := ssh.NewSignerFromKey(priv)
		if err != nil {
			t.Fatal(err)
		}
		return signer, priv
	}
	host, _ := newSigner()
	client, key := newSigner()
	encrypted, err := ssh.MarshalPrivateKeyWithPassphrase(key, "fixture", []byte("passphrase"))
	if err != nil {
		t.Fatal(err)
	}
	publicKey := client.PublicKey()
	cfg := &ssh.ServerConfig{
		PasswordCallback: func(conn ssh.ConnMetadata, pass []byte) (*ssh.Permissions, error) {
			if conn.User() == "alice" && string(pass) == "secret" {
				return nil, nil
			}
			return nil, os.ErrPermission
		},
		PublicKeyCallback: func(conn ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			if conn.User() == "alice" && bytes.Equal(key.Marshal(), publicKey.Marshal()) {
				return nil, nil
			}
			return nil, os.ErrPermission
		},
	}
	cfg.AddHostKey(host)
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go serveSFTPFixture(conn, cfg, root)
		}
	}()
	base := SFTPConfig{ID: "sftp", Address: listener.Addr().String(), Username: "alice", HostKey: host.PublicKey()}
	for _, auth := range []string{"password", "encrypted key"} {
		t.Run(auth, func(t *testing.T) {
			cfg := base
			if auth == "password" {
				cfg.Password = "secret"
			} else {
				cfg.PrivateKey = pem.EncodeToMemory(encrypted)
				cfg.Passphrase = "passphrase"
			}
			p, err := NewSFTP(cfg)
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			rows, err := p.List(t.Context(), "")
			if err != nil || len(rows) != 1 || rows[0].Path != "film.mkv" || rows[0].MediaKind != "video" {
				t.Fatalf("list %+v %v", rows, err)
			}
			stream, size, err := p.OpenRange(t.Context(), rows[0].Path, 6, 3)
			if err != nil {
				t.Fatal(err)
			}
			b, err := io.ReadAll(stream)
			stream.Close()
			if err != nil || string(b) != "byt" || size != 11 {
				t.Fatalf("read %q %d %v", b, size, err)
			}
		})
	}
	badKey, _ := newSigner()
	bad := base
	bad.HostKey = badKey.PublicKey()
	bad.Password = "secret"
	p, err := NewSFTP(bad)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if _, err := p.Stat(t.Context(), "film.mkv"); err == nil {
		t.Error("accepted unrecognized host key")
	}
	base.HostKey = nil
	if _, err := NewSFTP(base); err == nil {
		t.Error("allowed SFTP without host verification")
	}
}

func serveSFTPFixture(raw net.Conn, cfg *ssh.ServerConfig, root string) {
	defer raw.Close()
	server, channels, requests, err := ssh.NewServerConn(raw, cfg)
	if err != nil {
		return
	}
	defer server.Close()
	go ssh.DiscardRequests(requests)
	for channel := range channels {
		if channel.ChannelType() != "session" {
			_ = channel.Reject(ssh.Prohibited, "session required")
			continue
		}
		conn, requests, err := channel.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		for req := range requests {
			var subsystem struct{ Name string }
			accepted := req.Type == "subsystem" && ssh.Unmarshal(req.Payload, &subsystem) == nil && subsystem.Name == "sftp"
			_ = req.Reply(accepted, nil)
			if !accepted {
				continue
			}
			server, err := sftp.NewServer(conn, sftp.WithServerWorkingDirectory(root), sftp.ReadOnly())
			if err == nil {
				_ = server.Serve()
				_ = server.Close()
			}
			return
		}
	}
}
