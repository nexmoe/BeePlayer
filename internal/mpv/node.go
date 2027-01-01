package mpv

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"unsafe"

	"github.com/nexmoe/BeePlayer/internal/model"
)

// OwnedNode holds a Go-owned mpv node tree. Retain it through the C call and
// never pass it to mpv_free_node_contents, which only frees mpv-owned trees.
type OwnedNode struct {
	Node Node
	keep []any
}

func cString(s string) (*byte, []byte, error) {
	if strings.IndexByte(s, 0) >= 0 {
		return nil, nil, errors.New("mpv strings cannot contain NUL")
	}
	b := append([]byte(s), 0)
	return &b[0], b, nil
}
func readCString(p *byte) string {
	if p == nil {
		return ""
	}
	// Scan in page-bounded chunks using bytes.IndexByte (SIMD) so we never
	// touch an adjacent unmapped page while avoiding a byte-by-byte Go loop.
	const pageSize = 4096
	ptr := unsafe.Pointer(p)
	var n int
	for {
		cur := unsafe.Add(ptr, n)
		rem := pageSize - int(uintptr(cur)&(pageSize-1))
		if idx := bytes.IndexByte(unsafe.Slice((*byte)(cur), rem), 0); idx >= 0 {
			n += idx
			break
		}
		n += rem
	}
	if n == 0 {
		return ""
	}
	return string(unsafe.Slice(p, n))
}

// EncodeNode converts supported Go values to an ABI-compatible, Go-owned tree.
func EncodeNode(v any) (*OwnedNode, error) {
	o := new(OwnedNode)
	n, e := o.encode(v, 0)
	if e != nil {
		return nil, e
	}
	o.Node = n
	return o, nil
}
func (o *OwnedNode) encode(v any, depth int) (Node, error) {
	if depth > 100 {
		return Node{}, errors.New("mpv node nesting too deep")
	}
	var n Node
	switch x := v.(type) {
	case nil:
	case bool:
		n.Format = FormatFlag
		if x {
			n.Data = 1
		}
	case int:
		n.Format = FormatInt64
		n.Data = uint64(int64(x))
	case int64:
		n.Format = FormatInt64
		n.Data = uint64(x)
	case float64:
		n.Format = FormatDouble
		n.Data = math.Float64bits(x)
	case string:
		p, b, e := cString(x)
		if e != nil {
			return n, e
		}
		o.keep = append(o.keep, b)
		n.Format = FormatString
		n.Data = uint64(uintptr(unsafe.Pointer(p)))
	case []byte:
		b := append([]byte(nil), x...)
		a := &ByteArray{Size: uintptr(len(b))}
		if len(b) > 0 {
			a.Data = &b[0]
		}
		o.keep = append(o.keep, b, a)
		n.Format = FormatByteArray
		n.Data = uint64(uintptr(unsafe.Pointer(a)))
	case []any:
		values := make([]Node, len(x))
		for i, v := range x {
			child, e := o.encode(v, depth+1)
			if e != nil {
				return n, e
			}
			values[i] = child
		}
		l := &NodeList{Num: int32(len(values))}
		if len(values) > 0 {
			l.Values = &values[0]
		}
		o.keep = append(o.keep, values, l)
		n.Format = FormatNodeArray
		n.Data = uint64(uintptr(unsafe.Pointer(l)))
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		values := make([]Node, len(keys))
		ptrs := make([]*byte, len(keys))
		for i, k := range keys {
			p, b, e := cString(k)
			if e != nil {
				return n, e
			}
			o.keep = append(o.keep, b)
			ptrs[i] = p
			child, e := o.encode(x[k], depth+1)
			if e != nil {
				return n, e
			}
			values[i] = child
		}
		l := &NodeList{Num: int32(len(keys))}
		if len(keys) > 0 {
			l.Values = &values[0]
			l.Keys = &ptrs[0]
		}
		o.keep = append(o.keep, values, ptrs, l)
		n.Format = FormatNodeMap
		n.Data = uint64(uintptr(unsafe.Pointer(l)))
	default:
		return n, fmt.Errorf("unsupported mpv node value %T", v)
	}
	return n, nil
}

// DecodeNode copies an mpv-owned node tree into ordinary Go values.
func DecodeNode(n Node) (any, error) { return decodeNode(n, 0) }
func decodeNode(n Node, depth int) (any, error) {
	if depth > 100 {
		return nil, errors.New("mpv node nesting too deep")
	}
	switch n.Format {
	case FormatNone:
		return nil, nil
	case FormatFlag:
		return uint32(n.Data) != 0, nil
	case FormatInt64:
		return int64(n.Data), nil
	case FormatDouble:
		return math.Float64frombits(n.Data), nil
	case FormatString:
		p := *(*unsafe.Pointer)(unsafe.Pointer(&n.Data))
		if p == nil {
			return "", nil
		}
		return readCString((*byte)(p)), nil
	case FormatByteArray:
		p := *(*unsafe.Pointer)(unsafe.Pointer(&n.Data))
		if p == nil {
			return nil, errors.New("nil byte array")
		}
		a := (*ByteArray)(p)
		if a.Size > 1<<30 || (a.Size > 0 && a.Data == nil) {
			return nil, errors.New("invalid byte array")
		}
		return append([]byte{}, unsafe.Slice(a.Data, int(a.Size))...), nil
	case FormatNodeArray, FormatNodeMap:
		p := *(*unsafe.Pointer)(unsafe.Pointer(&n.Data))
		if p == nil {
			return nil, errors.New("nil node list")
		}
		l := (*NodeList)(p)
		if l.Num < 0 || l.Num > 1<<24 || (l.Num > 0 && l.Values == nil) {
			return nil, errors.New("invalid node list")
		}
		values := unsafe.Slice(l.Values, int(l.Num))
		if n.Format == FormatNodeArray {
			a := make([]any, len(values))
			for i := range values {
				v, e := decodeNode(values[i], depth+1)
				if e != nil {
					return nil, e
				}
				a[i] = v
			}
			return a, nil
		}
		if l.Num > 0 && l.Keys == nil {
			return nil, errors.New("missing node map keys")
		}
		keys := unsafe.Slice(l.Keys, int(l.Num))
		m := make(map[string]any, len(values))
		for i := range values {
			if keys[i] == nil {
				return nil, errors.New("nil node map key")
			}
			v, e := decodeNode(values[i], depth+1)
			if e != nil {
				return nil, e
			}
			m[readCString(keys[i])] = v
		}
		return m, nil
	default:
		return nil, fmt.Errorf("unsupported mpv node format %d", n.Format)
	}
}
func entries(v any) ([]any, error) {
	a, ok := v.([]any)
	if !ok {
		return nil, fmt.Errorf("expected node array, got %T", v)
	}
	return a, nil
}
func obj(v any) map[string]any              { m, _ := v.(map[string]any); return m }
func str(m map[string]any, k string) string { s, _ := m[k].(string); return s }
func flag(m map[string]any, k string) bool  { b, _ := m[k].(bool); return b }
func number(m map[string]any, k string) float64 {
	switch x := m[k].(type) {
	case int64:
		return float64(x)
	case float64:
		return x
	}
	return 0
}
func integer(m map[string]any, k string) int { return int(number(m, k)) }

func DecodeTracks(v any) ([]model.Track, error) {
	a, e := entries(v)
	if e != nil {
		return nil, e
	}
	r := make([]model.Track, 0, len(a))
	for _, x := range a {
		m := obj(x)
		if m == nil {
			return nil, errors.New("invalid track")
		}
		_, hasFF := m["ff-index"]
		r = append(r, model.Track{ID: integer(m, "id"), Type: model.TrackType(str(m, "type")), Title: str(m, "title"), Lang: str(m, "lang"), Codec: str(m, "codec"), External: flag(m, "external"), ExternalFilename: str(m, "external-filename"), FFIndex: integer(m, "ff-index"), HasFFIndex: hasFF, Default: flag(m, "default"), Forced: flag(m, "forced"), Selected: flag(m, "selected"), AlbumArt: flag(m, "albumart"), DemuxW: integer(m, "demux-w"), DemuxH: integer(m, "demux-h"), DemuxFPS: number(m, "demux-fps"), DemuxChannels: str(m, "demux-channels"), DemuxSampleRate: integer(m, "demux-samplerate"), DemuxBitrate: int64(number(m, "demux-bitrate")), DecoderDesc: str(m, "decoder-desc")})
	}
	return r, nil
}

// FindPlaylistEntry looks up an mpv playlist ID, which remains stable across moves.
func FindPlaylistEntry(v any, id int64) (int, string, bool) {
	if id == 0 {
		return 0, "", false
	}
	a, err := entries(v)
	if err != nil {
		return 0, "", false
	}
	for index, entry := range a {
		m := obj(entry)
		if entryID, _ := m["id"].(int64); entryID == id {
			return index, str(m, "filename"), true
		}
	}
	return 0, "", false
}

func DecodePlaylist(v any) ([]model.PlaylistItem, error) {
	a, e := entries(v)
	if e != nil {
		return nil, e
	}
	r := make([]model.PlaylistItem, 0, len(a))
	for _, x := range a {
		m := obj(x)
		if m == nil {
			return nil, errors.New("invalid playlist item")
		}
		fn := str(m, "filename")
		isNet := flag(m, "network") || (strings.Contains(fn, "://") && !(len(fn) >= 7 && strings.EqualFold(fn[:7], "file://")))
		r = append(r, model.PlaylistItem{Filename: fn, Title: str(m, "title"), IsCurrent: flag(m, "current"), IsPlaying: flag(m, "playing"), IsNetwork: isNet, Duration: number(m, "duration")})
	}
	return r, nil
}
func DecodeChapters(v any) ([]model.Chapter, error) {
	a, e := entries(v)
	if e != nil {
		return nil, e
	}
	r := make([]model.Chapter, 0, len(a))
	for i, x := range a {
		m := obj(x)
		if m == nil {
			return nil, errors.New("invalid chapter")
		}
		r = append(r, model.Chapter{Index: i, Title: str(m, "title"), Time: number(m, "time")})
	}
	return r, nil
}
func DecodeAudioDevices(v any) ([]model.AudioDevice, error) {
	a, e := entries(v)
	if e != nil {
		return nil, e
	}
	r := make([]model.AudioDevice, 0, len(a))
	for _, x := range a {
		m := obj(x)
		if m == nil {
			return nil, errors.New("invalid audio device")
		}
		r = append(r, model.AudioDevice{Name: str(m, "name"), Desc: str(m, "description")})
	}
	return r, nil
}
func DecodeFilters(v any) ([]model.Filter, error) {
	a, e := entries(v)
	if e != nil {
		return nil, e
	}
	r := make([]model.Filter, 0, len(a))
	for _, x := range a {
		m := obj(x)
		if m == nil {
			return nil, errors.New("invalid filter")
		}
		p := map[string]string{}
		for k, v := range obj(m["params"]) {
			p[k] = fmt.Sprint(v)
		}
		enabled := true
		if b, ok := m["enabled"].(bool); ok {
			enabled = b
		}
		r = append(r, model.Filter{Name: str(m, "name"), Label: str(m, "label"), Params: p, Enabled: enabled})
	}
	return r, nil
}
