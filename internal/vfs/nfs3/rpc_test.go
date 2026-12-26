package nfs3

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestXDRAndFragmentedRPCFrames(t *testing.T) {
	var encoded encoder
	encoded.u32(0x89abcdef)
	encoded.u64(1 << 40)
	encoded.text("a")
	encoded.opaque([]byte{1, 2, 3})
	want := []byte{0x89, 0xab, 0xcd, 0xef, 0, 0, 1, 0, 0, 0, 0, 0, 0, 0, 0, 1, 'a', 0, 0, 0, 0, 0, 0, 3, 1, 2, 3, 0}
	if !bytes.Equal(encoded, want) {
		t.Fatalf("encoded %x", encoded)
	}
	x := decoder{data: encoded}
	if n := x.u32(); n != 0x89abcdef || x.u64() != 1<<40 || x.text(1) != "a" || !bytes.Equal(x.opaque(3), []byte{1, 2, 3}) || x.err != nil {
		t.Fatalf("decoded %+v", x)
	}
	bad := decoder{data: encoded[12:17]}
	bad.text(1)
	if bad.err == nil {
		t.Fatal("truncated padding accepted")
	}
	bad = decoder{data: []byte{255, 255, 255, 255}}
	bad.opaque(64)
	if bad.err == nil {
		t.Fatal("oversized string accepted")
	}

	first := binary.BigEndian.AppendUint32(nil, 3)
	first = append(first, 'x', 'd', 'r')
	first = binary.BigEndian.AppendUint32(first, 0x80000002)
	first = append(first, 'v', '3')
	data, err := readRecord(bytes.NewReader(first))
	if err != nil || string(data) != "xdrv3" {
		t.Fatalf("read %q %v", data, err)
	}
	var framed bytes.Buffer
	if err = writeRecord(&framed, data); err != nil {
		t.Fatal(err)
	}
	if binary.BigEndian.Uint32(framed.Bytes()) != 0x80000005 {
		t.Fatalf("frame: %x", framed.Bytes())
	}
	if _, err = readRecord(bytes.NewReader(binary.BigEndian.AppendUint32(nil, maxRecord+1))); err == nil {
		t.Fatal("oversized record accepted")
	}
	for _, prefix := range []int{1, 6, len(first) - 1} {
		if _, err = readRecord(bytes.NewReader(first[:prefix])); err == nil {
			t.Fatal("truncated record accepted")
		}
	}
}

func rpcFixture(t *testing.T, handle func(uint32, uint32, *decoder, encoder) encoder) uint16 {
	t.Helper()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				for {
					conn.SetDeadline(time.Now().Add(5 * time.Second))
					record, err := readRecord(conn)
					if err != nil {
						return
					}
					x := &decoder{data: record}
					xid := x.u32()
					if x.u32() != 0 || x.u32() != 2 {
						t.Error("invalid RPC call")
						return
					}
					prog, vers, proc := x.u32(), x.u32(), x.u32()
					if vers != 3 && prog != portmapProgram || vers != 2 && prog == portmapProgram {
						t.Errorf("unexpected version %d", vers)
					}
					authType := x.u32()
					auth := &decoder{data: x.opaque(400)}
					if prog != portmapProgram {
						auth.u32()
						if authType != 1 || auth.text(255) != "test-host" || auth.u32() != 501 || auth.u32() != 20 || auth.u32() != 1 || auth.u32() != 80 {
							t.Errorf("invalid AUTH_SYS %x", record)
						}
					}
					x.u32()
					x.opaque(400)
					var response encoder
					for _, word := range []uint32{xid, 1, 0, 0, 0, 0} {
						response.u32(word)
					}
					response = handle(prog, proc, x, response)
					if err := writeRecord(conn, response); err != nil {
						return
					}
				}
			}()
		}
	}()
	return uint16(listener.Addr().(*net.TCPAddr).Port)
}

func addAttrs(e *encoder, kind uint32, size uint64) {
	for _, word := range []uint32{kind, 0644, 1, 501, 20} {
		e.u32(word)
	}
	e.u64(size)
	e.fixed(make([]byte, 32))
	for range 3 {
		e.u32(100)
		e.u32(123)
	}
}

func TestNFS3MountLookupReaddirAndRead(t *testing.T) {
	const content = "123456789abcdef"
	mountPort := rpcFixture(t, func(program, procedure uint32, x *decoder, out encoder) encoder {
		if program != mountProgram || procedure != 1 || x.text(1024) != "/export" {
			t.Error("wrong MOUNT call")
		}
		out.u32(0)
		out.opaque([]byte("root"))
		out.u32(1)
		out.u32(1)
		return out
	})
	pmapPort := rpcFixture(t, func(program, procedure uint32, x *decoder, out encoder) encoder {
		if program != portmapProgram || procedure != 3 || x.u32() != mountProgram || x.u32() != 3 || x.u32() != 6 || x.u32() != 0 {
			t.Error("wrong portmapper request")
		}
		out.u32(uint32(mountPort))
		return out
	})
	nfsPort := rpcFixture(t, func(program, procedure uint32, x *decoder, out encoder) encoder {
		if program != nfsProgram {
			t.Error("wrong NFS RPC program")
		}
		h := string(x.opaque(64))
		out.u32(0)
		switch procedure {
		case 1:
			if h != "root" {
				t.Error("wrong GETATTR handle")
			}
			addAttrs(&out, typeDirectory, 0)
		case 3:
			if h != "root" || x.text(255) != "movie.mkv" {
				t.Error("wrong LOOKUP name")
			}
			out.opaque([]byte("file"))
			out.u32(1)
			addAttrs(&out, typeFile, uint64(len(content)))
			out.u32(0)
		case 17:
			cookie := x.u64()
			verifier := x.fixed(8)
			if h != "root" || x.u32() != 32768 || x.u32() != 131072 || cookie > 1 {
				t.Error("wrong READDIRPLUS request")
			}
			if cookie == 1 && string(verifier) != "verifier" {
				t.Error("missing READDIRPLUS cookie verifier")
			}
			out.u32(0)
			out.fixed([]byte("verifier"))
			out.u32(1)
			out.u64(cookie + 2)
			name := []string{"movie.mkv", "other.mkv"}[cookie]
			out.text(name)
			out.u64(cookie + 1)
			out.u32(1)
			addAttrs(&out, typeFile, uint64(len(content)))
			out.u32(1)
			out.opaque([]byte("file"))
			out.u32(0)
			out.u32(uint32(cookie))
		case 6:
			offset, n := int(x.u64()), int(x.u32())
			if h != "file" || offset < 0 || offset >= len(content) {
				t.Errorf("wrong READ range %s %d:%d", h, offset, n)
			}
			last := min(len(content), offset+n)
			out.u32(0)
			out.u32(uint32(last - offset))
			if last == len(content) {
				out.u32(1)
			} else {
				out.u32(0)
			}
			out.opaque([]byte(content[offset:last]))
		default:
			t.Errorf("unexpected call %d", procedure)
		}
		return out
	})
	c, err := Dial(t.Context(), Config{Host: "127.0.0.1", Export: "/export", PortmapperPort: pmapPort, NFSPort: nfsPort, MachineName: "test-host", UID: 501, GID: 20, Groups: []uint32{80}})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	rows, err := c.List(t.Context(), "")
	var names []string
	for _, row := range rows {
		names = append(names, row.Name+":"+strconv.FormatInt(row.Size, 10))
	}
	if err != nil || strings.Join(names, ",") != fmt.Sprintf("movie.mkv:%d,other.mkv:%d", len(content), len(content)) {
		t.Fatalf("list %v %v", rows, err)
	}
	if _, err := c.Stat(t.Context(), "../escape"); err == nil {
		t.Fatal("accepted traversal")
	}
	f, info, err := c.Open(t.Context(), "movie.mkv")
	if err != nil || !info.IsRegular || info.Size != int64(len(content)) {
		t.Fatalf("open %+v %v", info, err)
	}
	buf := make([]byte, 7)
	n, err := f.ReadAt(buf, 11)
	if err != io.EOF || string(buf[:n]) != content[11:] {
		t.Fatalf("range %q %v", buf[:n], err)
	}
}
