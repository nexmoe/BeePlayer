package cast

import (
	"encoding/binary"
	"encoding/json"
	"io"
	"io/fs"
)

// Cast V2 frames contain a big-endian length and a CastMessage protobuf.
// Only the string payload is used for media transport. Keep binary frames
// separate and bound the allocation before consuming any receiver data.
type castFrame struct {
	source, destination, namespace string
	payload                        []byte
}

func writeCast(w io.Writer, source, dest, namespace string, v any) error {
	payload, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if len(payload) > 64<<10 {
		return fs.ErrInvalid
	}
	buf := []byte{0, 0, 0, 0, 8, 0}
	field := func(key byte, data []byte) {
		buf = binary.AppendUvarint(append(buf, key), uint64(len(data)))
		buf = append(buf, data...)
	}
	field(18, []byte(source))
	field(26, []byte(dest))
	field(34, []byte(namespace))
	buf = append(buf, 40, 0)
	field(50, payload)
	binary.BigEndian.PutUint32(buf, uint32(len(buf)-4))
	_, err = w.Write(buf)
	return err
}

func readCast(r io.Reader) (castFrame, error) {
	var f castFrame
	var size uint32
	if err := binary.Read(r, binary.BigEndian, &size); err != nil {
		return f, err
	}
	if size == 0 || size > 256<<10 {
		return f, fs.ErrInvalid
	}
	buf := make([]byte, size)
	if _, err := io.ReadFull(r, buf); err != nil {
		return f, err
	}
	for len(buf) > 0 {
		tag, n := binary.Uvarint(buf)
		if n <= 0 {
			return f, fs.ErrInvalid
		}
		buf = buf[n:]
		v, n := binary.Uvarint(buf)
		if n <= 0 {
			return f, fs.ErrInvalid
		}
		buf = buf[n:]
		if tag&7 == 0 {
			continue
		}
		if tag&7 != 2 || v > uint64(len(buf)) {
			return f, fs.ErrInvalid
		}
		switch tag {
		case 18:
			f.source = string(buf[:v])
		case 26:
			f.destination = string(buf[:v])
		case 34:
			f.namespace = string(buf[:v])
		case 50:
			f.payload = buf[:v]
		}
		buf = buf[v:]
	}
	return f, nil
}
