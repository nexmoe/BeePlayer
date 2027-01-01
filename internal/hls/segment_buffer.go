package hls

import (
	"bytes"
	"errors"
	"io"
	"os"
)

const segmentMemoryLimit = 256 << 10

// segmentBody may read a private scratch file or the payload in a shared
// cache file. Each consumer gets its own seek position.
type segmentBody struct {
	data         []byte
	file         *os.File
	path         string
	offset, size int64
}

func (b *segmentBody) reader() *io.SectionReader {
	var source io.ReaderAt = bytes.NewReader(b.data)
	if b.file != nil {
		source = b.file
	}
	return io.NewSectionReader(source, b.offset, b.size)
}

func (b *segmentBody) close() {
	if b.file != nil {
		_ = b.file.Close()
	}
	if b.path != "" {
		_ = os.Remove(b.path)
	}
}

type segmentBuffer struct {
	segmentBody
	err error
}

func (b *segmentBuffer) Write(p []byte) (int, error) {
	if b.err != nil {
		return 0, b.err
	}
	if b.file == nil && b.size+int64(len(p)) <= segmentMemoryLimit {
		b.data = append(b.data, p...)
		b.size += int64(len(p))
		return len(p), nil
	}
	if b.file == nil {
		b.file, b.err = os.CreateTemp("", "bee-hls-*")
		if b.err != nil {
			return 0, b.err
		}
		// Keep scratch allocations private and let the OS reclaim them even
		// after a process kill. On platforms that can't unlink an open file,
		// keep the name until close.
		if err := os.Remove(b.file.Name()); err != nil && !errors.Is(err, os.ErrNotExist) {
			b.path = b.file.Name()
		}
		_, b.err = b.file.Write(b.data)
		b.data = nil
		if b.err != nil {
			return 0, b.err
		}
	}
	var n int
	n, b.err = b.file.Write(p)
	b.size += int64(n)
	return n, b.err
}

// Capture failures must never interrupt a response already being played.
type bestEffortCapture struct{ buffer *segmentBuffer }

func (c bestEffortCapture) Write(p []byte) (int, error) {
	_, _ = c.buffer.Write(p)
	return len(p), nil
}
