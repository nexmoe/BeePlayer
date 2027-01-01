package agentpane

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"testing"

	"github.com/nexmoe/BeePlayer/internal/harness"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar/internal/sidebartest"
)

func TestConversationCameraOrientation(t *testing.T) {
	// Given a JPEG whose top left quadrant is red.
	src := image.NewRGBA(image.Rect(0, 0, 80, 60))
	for y := range 30 {
		for x := range 40 {
			src.SetRGBA(x, y, color.RGBA{R: 255, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, src, nil); err != nil {
		t.Fatal(err)
	}
	// When a camera requests rotation or mirroring, the pixels themselves must
	// be corrected before the attachment loses its EXIF metadata.
	for idx, corner := range []image.Point{{0, 0}, {1, 0}, {1, 1}, {0, 1}, {0, 0}, {1, 0}, {1, 1}, {0, 1}} {
		tag := make([]byte, 26)
		var order binary.ByteOrder = binary.BigEndian
		copy(tag, "MM")
		if idx%2 == 0 {
			order = binary.LittleEndian
			copy(tag, "II")
		}
		order.PutUint16(tag[2:], 42)
		order.PutUint32(tag[4:], 8)
		order.PutUint16(tag[8:], 1)
		order.PutUint16(tag[10:], 0x112)
		order.PutUint16(tag[12:], 3)
		order.PutUint32(tag[14:], 1)
		order.PutUint16(tag[18:], uint16(idx+1))
		data := bytes.Join([][]byte{buf.Bytes()[:2], {0xff, 0xe1, 0, 34, 'E', 'x', 'i', 'f', 0, 0}, tag, buf.Bytes()[2:]}, nil)
		parts, err := prepareImage(data)
		if err != nil || len(parts) != 1 {
			t.Fatal(err, len(parts))
		}
		img, err := jpeg.Decode(bytes.NewReader(parts[0].Data))
		if err != nil {
			t.Fatal(err)
		}
		want := src.Bounds().Size()
		if idx >= 4 {
			want.X, want.Y = want.Y, want.X
		}
		r, _, _, _ := img.At(10+corner.X*(want.X-20), 10+corner.Y*(want.Y-20)).RGBA()
		if img.Bounds().Size() != want || r < 0xc000 {
			t.Errorf("orientation %d: %v, red=%d", idx+1, img.Bounds(), r)
		}
	}
}

func TestConversationPendingImages(t *testing.T) {
	// Given image imports in progress and an existing file message.
	svc := sidebartest.NewService(t, true)
	a := New(Host{ChatScope: "demo", Active: func() bool { return true }, Post: func(f func()) bool { f(); return true }, Show: func() {}})
	a.svc = svc
	defer a.Close()
	a.NewChat()
	id := a.ThreadID()
	a.SetAttachments([]harness.ImageAttachment{{ID: "pending-1"}, {ID: "pending-2"}})
	msg := harness.Message{ID: "one", ThreadID: id, Text: "read", Parts: []harness.Part{{Type: harness.PartText, Text: "read"}, {Type: harness.PartFile, Text: "notes.txt", FilePath: "/tmp/notes.txt"}}}
	// When the user changes threads during an edit, a late result belongs
	// to the original draft even while that draft is hidden by an edit.
	a.startEditMessage(msg)
	a.NewChat()
	a.startEditMessage(msg)
	a.finishImage(id, "pending-1", harness.ImageAttachment{ID: "saved"}, nil)
	if len(a.attachments.Peek()) != 0 || a.EditingID() != "" || len(a.attachedFiles.Peek()) != 0 {
		t.Fatal("edit crossed threads")
	}
	a.OpenChat(id)
	if len(a.attachments.Peek()) != 0 || len(a.attachedFiles.Peek()) != 1 || a.attachedFiles.Peek()[0].Path != "/tmp/notes.txt" {
		t.Fatal("lost file during edit")
	}
	a.cancelEditMessage()
	a.finishImage(id, "pending-2", harness.ImageAttachment{}, os.ErrNotExist)
	a.finishImage(id, "pending-2", harness.ImageAttachment{ID: "deleted"}, nil)
	// Then neither a failed import nor a removed pending image is resurrected.
	if got := a.attachments.Peek(); len(got) != 1 || got[0].ID != "saved" || len(a.attachedFiles.Peek()) != 0 {
		t.Fatalf("got %+v", got)
	}
	msg.ImageIDs = []string{"missing"}
	a.startEditMessage(msg)
	if a.EditingID() != "" || len(a.attachments.Peek()) != 1 {
		t.Error("missing attachment overwrote draft")
	}
}

func TestConversationImageLimits(t *testing.T) {
	// Given two different screenshots, an incomplete sequence stays separate.
	imgs := []harness.ImageAttachment{{Name: "a (1 of 2).jpg"}, {Name: "b (2 of 2).jpg"}}
	if len(w4GroupSlices(imgs)) != 2 {
		t.Fatal("grouped unrelated images")
	}
	// When the selected file disappears or exceeds the input limit, both
	// file and paste paths must report the error.
	path := filepath.Join(t.TempDir(), "img.jpg")
	if _, err := readComposerImage(path); err == nil {
		t.Fatal("read missing file")
	}
	data := make([]byte, composerImageMaxBytes+1)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := readComposerImage(path); err == nil {
		t.Fatal("accepted oversized file")
	}
	if _, err := prepareImage(data); err == nil {
		t.Fatal("accepted oversized clipboard image")
	}
}
