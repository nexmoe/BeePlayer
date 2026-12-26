package vfs

import (
	"bufio"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestFTPAndExplicitFTPSListingAndREST(t *testing.T) {
	for _, secure := range []bool{false, true} {
		t.Run(strconv.FormatBool(secure), func(t *testing.T) {
			var serverTLS, clientTLS *tls.Config
			if secure {
				fixture := httptest.NewTLSServer(nil)
				serverTLS = fixture.TLS.Clone()
				clientTLS = fixture.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
				fixture.Close()
			}
			listener, err := net.Listen("tcp4", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer listener.Close()
			go func() {
				for {
					control, err := listener.Accept()
					if err != nil {
						return
					}
					go ftpFixture(t, control, serverTLS)
				}
			}()
			f, err := NewFTP(FTPConfig{ID: "ftp", Address: listener.Addr().String(), Root: "/Videos", Username: "alice", Password: "secret", ExplicitTLS: secure, TLSConfig: clientTLS})
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			rows, err := f.List(t.Context(), "")
			if err != nil || len(rows) != 2 || rows[0].Name != "电影.mkv" || rows[0].ETag == "" || !rows[1].IsDir {
				t.Fatalf("listing %+v %v", rows, err)
			}
			info, err := f.Stat(t.Context(), "电影.mkv")
			if err != nil || info.Size != 10 || info.ModTime.IsZero() {
				t.Fatalf("stat %+v %v", info, err)
			}
			reader, size, err := f.OpenRange(t.Context(), "电影.mkv", 4, 3)
			if err != nil {
				t.Fatal(err)
			}
			b, err := io.ReadAll(reader)
			if err != nil || string(b) != "456" || size != 10 {
				t.Fatalf("read %q %d %v", b, size, err)
			}
			if err := reader.Close(); err != nil {
				t.Fatal(err)
			}
			reader, _, err = f.OpenRange(t.Context(), "电影.mkv", 7, -1)
			if err != nil {
				t.Fatal(err)
			}
			b, err = io.ReadAll(reader)
			if err != nil || string(b) != "789" {
				t.Fatalf("full remainder %q %v", b, err)
			}
			if err := reader.Close(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func ftpFixture(t *testing.T, socket net.Conn, config *tls.Config) {
	t.Helper()
	defer socket.Close()
	socket.SetDeadline(time.Now().Add(5 * time.Second))
	conn := socket
	var passive net.Listener
	defer func() {
		if passive != nil {
			passive.Close()
		}
	}()
	buf := bufio.NewReader(conn)
	send := func(line string) { fmt.Fprint(conn, line+"\r\n") }
	send("220 test FTP")
	offset := 0
	protected := false
	utf8 := false
	encrypted := false
	for {
		line, err := buf.ReadString('\n')
		if err != nil {
			return
		}
		cmd, arg, _ := strings.Cut(strings.TrimRight(line, "\r\n"), " ")
		switch cmd {
		case "AUTH":
			if config == nil || arg != "TLS" {
				t.Error("unexpected AUTH")
				return
			}
			send("234 switch to TLS")
			conn = tls.Server(socket, config)
			buf = bufio.NewReader(conn)
			encrypted = true
		case "USER":
			if arg != "alice" || config != nil && !encrypted {
				t.Error("insecure or wrong FTP user")
			}
			send("331 password")
		case "PASS":
			if arg != "secret" {
				t.Error("wrong password")
			}
			send("230 authenticated")
		case "PBSZ", "TYPE":
			send("200 OK")
		case "PROT":
			protected = arg == "P"
			send("200 protected")
		case "OPTS":
			utf8 = arg == "UTF8 ON"
			send("200 UTF-8")
		case "PASV":
			if passive != nil {
				passive.Close()
			}
			passive, err = net.Listen("tcp4", "127.0.0.1:0")
			if err != nil {
				t.Error(err)
				return
			}
			port := passive.Addr().(*net.TCPAddr).Port
			// A hostile PASV address must be ignored in favor of the control peer.
			send(fmt.Sprintf("227 entering passive (203,0,113,40,%d,%d)", port/256, port%256))
		case "MLST":
			if !utf8 || arg != "/Videos/电影.mkv" {
				t.Errorf("expected UTF-8 path, got %s", arg)
			}
			send("250-Entry")
			send(" type=file;size=10;modify=20260105080706; /Videos/电影.mkv")
			send("250 End")
		case "REST":
			offset, err = strconv.Atoi(arg)
			if err != nil || offset < 0 || offset > 10 {
				t.Errorf("invalid REST %q", arg)
				return
			}
			send("350 offset received")
		case "MLSD", "RETR":
			if passive == nil || config != nil && !protected {
				t.Error("unsafe data channel")
				return
			}
			if cmd == "MLSD" && arg != "/Videos" || cmd == "RETR" && arg != "/Videos/电影.mkv" {
				t.Errorf("unexpected FTP path %s", arg)
			}
			send("150 starting")
			data, err := passive.Accept()
			passive.Close()
			passive = nil
			if err != nil {
				t.Error(err)
				return
			}
			data.SetDeadline(time.Now().Add(3 * time.Second))
			if protected {
				data = tls.Server(data, config)
			}
			if cmd == "MLSD" {
				io.WriteString(data, "type=file;size=10;modify=20260105080706; 电影.mkv\r\ntype=dir; Series\r\ntype=pdir; ..\r\n")
			} else {
				io.WriteString(data, "0123456789"[offset:])
			}
			data.Close()
			send("226 transfer complete")
		default:
			t.Errorf("unexpected FTP command %q", cmd)
			send("500 unsupported")
		}
	}
}
