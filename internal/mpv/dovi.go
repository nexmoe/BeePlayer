package mpv

import (
	"bytes"
	"errors"
	"io"
	"sort"
)

// DoviInfo identifies a Dolby Vision configuration or HEVC RPU.
// Profile zero and an empty EL indicate that no supported profile was found.
// EL is "FEL", "MEL", or empty when the RPU does not contain enough data.
type DoviInfo struct {
	Profile, Level, Compatibility int
	EL                            string
}

// ScanDovi reads at most limit bytes and stops as soon as it can identify
// the profile and, for profile 7, the enhancement layer. Preserve incomplete
// headers and transport packets across reads, not the whole scan window.
func ScanDovi(r io.Reader, limit int64) (DoviInfo, error) {
	if r == nil || limit <= 0 {
		return DoviInfo{}, errors.New("invalid Dolby Vision scan input or limit")
	}
	const chunk = 64 << 10
	buf := make([]byte, min(limit, chunk+maxRPUBytes+3))
	var streams map[uint16]*doviTSStream
	var config DoviInfo
	var raw rpuScanner
	packetSize, keep, skip := -1, 0, 0
	emptyReads := 0
	for {
		n, err := r.Read(buf[keep : keep+int(min(limit, chunk))])
		if n == 0 && err == nil {
			emptyReads++
			if emptyReads >= 100 {
				return DoviInfo{}, io.ErrNoProgress
			}
			continue
		}
		emptyReads = 0
		limit -= int64(n)
		final := limit == 0 || err != nil
		data := buf[:keep+n]
		if packetSize < 0 {
			// Detect TS/M2TS only once, after up to three sync bytes.
			if len(data) < 3*192 && !final {
				// Short reads can split even the four-byte M2TS prefix. If
				// there is no possible sync byte yet, a complete raw header
				// can still finish the scan without waiting for more data.
				if bytes.IndexByte(data, 0x47) < 0 {
					config = scanDoviConfig(data)
					if config.Profile != 0 && config.Profile != 7 {
						return config, nil
					}
					var probe rpuScanner
					if info, _ := probe.scan(data, false); info.Profile != 0 {
						return config.withRPU(info), nil
					}
				}
				keep = len(data)
				continue
			}
			var offset int
			packetSize, offset = transportPacketSize(data)
			if packetSize > 0 {
				data = data[offset:]
				streams = make(map[uint16]*doviTSStream)
			}
		}
		var info DoviInfo
		if packetSize > 0 {
			info, data = scanTransport(data, packetSize, streams, final)
		} else {
			if config.Profile == 0 {
				config = scanDoviConfig(data)
				if config.Profile != 0 && config.Profile != 7 {
					return config, nil
				}
			}
			var tail []byte
			info, tail = raw.scan(data[skip:], final)
			// Retain a possible split configuration box independently of
			// the RPU scanner, without counting old candidates a second time.
			left := max(len(tail), min(len(data), 31))
			skip = left - len(tail)
			data = data[len(data)-left:]
		}
		if info.Profile != 0 {
			return config.withRPU(info), nil
		}
		if err != nil && err != io.EOF {
			return DoviInfo{}, err
		}
		if final {
			return config, nil
		}
		keep = copy(buf, data)
	}
}

func (config DoviInfo) withRPU(rpu DoviInfo) DoviInfo {
	if config.Profile == 0 {
		return rpu
	}
	if config.Profile == rpu.Profile {
		config.EL = rpu.EL
	}
	return config
}

// A version 1 Dolby Vision configuration box has a 24-byte record after
// the ISO BMFF box header. Only accept supported profiles with an RPU.
func scanDoviConfig(data []byte) DoviInfo {
	for len(data) >= 32 {
		i := bytes.Index(data, []byte("\x00\x00\x00\x20dv"))
		if i < 0 || len(data)-i < 32 {
			break
		}
		box := data[i : i+32]
		data = data[i+6:]
		if (box[6] != 'c' && box[6] != 'v') || box[7] != 'C' || box[8] != 1 || box[9] != 0 || box[11]&4 == 0 {
			continue
		}
		switch profile := int(box[10] >> 1); profile {
		case 4, 5, 7, 8:
			return DoviInfo{Profile: profile, Level: int((box[10]&1)<<5 | box[11]>>3), Compatibility: int(box[12] >> 4)}
		}
	}
	return DoviInfo{}
}

// HEVC RPU field layout and profile inference follow FFmpeg's LGPL-2.1+
// dovi_rpudec.c and dovi_rpu.c (Copyright 2021 Jan Ekström, 2021-2024
// Niklas Haas). Unsupported syntax is left unidentified.
type doviBits struct {
	data []byte
	pos  int
	err  bool
}

func (b *doviBits) bits(n int) uint64 {
	if n < 0 || n > 32 || n > len(b.data)*8-b.pos {
		b.err = true
		return 0
	}
	var value uint64
	for i := 0; i < n; i++ {
		value = value<<1 | uint64((b.data[b.pos/8]>>uint(7-b.pos%8))&1)
		b.pos++
	}
	return value
}

func (b *doviBits) ue() uint64 {
	zeros := 0
	for !b.err && b.bits(1) == 0 {
		zeros++
		if zeros > 31 {
			b.err = true
			return 0
		}
	}
	return (uint64(1)<<zeros - 1) + b.bits(zeros)
}

func (b *doviBits) coeff(kind, denom int) uint64 {
	if kind == 1 {
		return b.bits(32)
	}
	whole := b.ue()
	return whole<<denom | b.bits(denom)
}

const maxRPUBytes = 16384

type rpuScanner struct{ candidates int }

// scan returns only the suffix that might still form a complete RPU.
func (s *rpuScanner) scan(data []byte, final bool) (DoviInfo, []byte) {
	needle := []byte{0x7c, 1, 0x19}
	for s.candidates < 4096 {
		i := bytes.Index(data, needle)
		if i < 0 {
			return DoviInfo{}, data[max(0, len(data)-2):]
		}
		data = data[i:]
		payload := data[3:min(len(data), 3+maxRPUBytes)]
		info, truncated := decodeRPU(payload)
		if truncated && !final && len(payload) < maxRPUBytes {
			return DoviInfo{}, data
		}
		s.candidates++
		if info.Profile != 0 {
			return info, nil
		}
		data = data[3:]
	}
	return DoviInfo{}, nil
}

func decodeRPU(payload []byte) (DoviInfo, bool) {
	var rbsp [maxRPUBytes]byte
	n, zeros := 0, 0
	for _, c := range payload {
		if zeros >= 2 && c == 3 {
			zeros = 0
			continue
		}
		rbsp[n] = c
		n++
		if c == 0 {
			zeros++
		} else {
			zeros = 0
		}
	}
	b := doviBits{data: rbsp[:n]}
	info := b.parseRPU()
	return info, b.err
}

func (b *doviBits) parseRPU() DoviInfo {
	if b.bits(6) != 2 {
		return DoviInfo{}
	}
	format, profile := b.bits(11), b.bits(4)
	b.bits(4) // level
	if b.bits(1) == 0 {
		return DoviInfo{}
	}
	b.bits(1) // chroma resampling
	kind := int(b.bits(2))
	denom := 32
	if kind == 0 {
		denom = int(b.ue())
	} else if kind != 1 {
		return DoviInfo{}
	}
	if denom < 13 || denom > 32 {
		return DoviInfo{}
	}
	b.bits(2) // normalized idc
	fullRange := b.bits(1) != 0
	if format&0x700 != 0 {
		return DoviInfo{}
	}
	bl, el, vdr := b.ue(), b.ue(), b.ue()
	el &= 0xff
	if bl > 8 || el > 8 || vdr > 8 {
		return DoviInfo{}
	}
	b.bits(1) // spatial resampling
	compression := b.bits(3)
	elResample, disabled := b.bits(1) != 0, b.bits(1) != 0
	dmPresent, previous := b.bits(1) != 0, b.bits(1) != 0
	if b.err || compression > 1 || (compression != 0 && !dmPresent) {
		return DoviInfo{}
	}
	info := DoviInfo{}
	switch {
	case profile == 0 && fullRange && disabled:
		info.Profile = 5
	case profile == 1 && elResample && !disabled && vdr == 4:
		info.Profile = 7
	case profile == 1 && elResample && !disabled:
		info.Profile = 4
	case profile == 1:
		info.Profile = 8
	default:
		return DoviInfo{}
	}
	if info.Profile != 7 || previous {
		return info
	}
	// Skip reshaping curves to reach NLQ's residual parameters.
	b.ue()
	b.ue()
	b.ue() // mapping ID, color space and chroma format
	var pieces [3]int
	for c := range pieces {
		count := b.ue()
		if count > 7 {
			return info
		}
		pieces[c] = int(count) + 1
		for i := 0; i < pieces[c]+1; i++ {
			b.bits(int(bl) + 8)
		}
	}
	if b.bits(3) != 0 {
		return info
	}
	b.bits(int(bl) + 8)
	b.bits(int(bl) + 8) // NLQ pivots
	b.ue()
	b.ue() // partitions
	for _, n := range pieces {
		for i := 0; i < n; i++ {
			mapping := b.ue()
			switch mapping {
			case 0:
				order := b.ue() + 1
				if order > 2 {
					return info
				}
				if order == 1 && b.bits(1) != 0 {
					return info
				}
				for k := uint64(0); k <= order; k++ {
					b.coeff(kind, denom)
				}
			case 1:
				order := b.bits(2) + 1
				if order > 3 {
					return info
				}
				b.coeff(kind, denom)
				for k := uint64(0); k < order*7; k++ {
					b.coeff(kind, denom)
				}
			default:
				return info
			}
		}
	}
	var slope uint64
	for c := 0; c < 3; c++ {
		b.bits(int(el) + 8)
		b.coeff(kind, denom) // vdr in max
		value := b.coeff(kind, denom)
		if kind == 1 {
			value &= 0x7fffffff
		} // floating-point negative zero
		slope |= value
		b.coeff(kind, denom) // threshold
	}
	if !b.err {
		info.EL = "MEL"
		if slope != 0 {
			info.EL = "FEL"
		}
	}
	return info
}

func transportPacketSize(data []byte) (int, int) {
	for _, size := range []int{188, 192} {
		for offset := 0; offset < size && offset+size*2 < len(data); offset++ {
			if data[offset] == 0x47 && data[offset+size] == 0x47 && data[offset+size*2] == 0x47 {
				return size, offset
			}
		}
	}
	return 0, 0
}

type doviTSStream struct {
	rpuScanner
	data, header             []byte
	continuity               byte
	haveContinuity, inHeader bool
}

func (s *doviTSStream) appendPayload(payload []byte, start bool) {
	if start {
		s.header = nil
		s.inHeader = true
	}
	if s.inHeader {
		s.header = append(s.header, payload...)
		if len(s.header) < 4 {
			return
		}
		id := s.header[3]
		if !bytes.Equal(s.header[:3], []byte{0, 0, 1}) || (id != 0xbd && (id < 0xe0 || id > 0xef)) {
			s.data = append(s.data, s.header...)
			s.header = nil
			s.inHeader = false
			return
		}
		if len(s.header) < 9 {
			return
		}
		headerLen := 9 + int(s.header[8])
		if len(s.header) < headerLen {
			return
		}
		s.data = append(s.data, s.header[headerLen:]...)
		s.header = nil
		s.inHeader = false
		return
	}
	s.data = append(s.data, payload...)
}

func scanTransport(data []byte, size int, streams map[uint16]*doviTSStream, final bool) (DoviInfo, []byte) {
	for len(data) >= size || (final && len(data) >= 188) {
		p := data[:188]
		data = data[min(size, len(data)):]
		if p[0] != 0x47 || p[1]&0x80 != 0 {
			continue
		}
		pid := uint16(p[1]&0x1f)<<8 | uint16(p[2])
		control := (p[3] >> 4) & 3
		if control == 0 || control == 2 || p[3]&0xc0 != 0 {
			continue
		}
		start := 4
		if control == 3 {
			start += 1 + int(p[4])
		}
		if start >= len(p) {
			continue
		}
		s := streams[pid]
		if s == nil {
			s = &doviTSStream{}
			streams[pid] = s
		}
		continuity := p[3] & 15
		discontinuity := control == 3 && p[4] > 0 && p[5]&0x80 != 0
		if s.haveContinuity && !discontinuity {
			if continuity == s.continuity {
				continue
			} // duplicate packet
			discontinuity = continuity != (s.continuity+1)&15
		}
		if discontinuity {
			if info, _ := s.scan(s.data, true); info.Profile != 0 {
				return info, nil
			}
			s.data, s.header, s.inHeader = nil, nil, false
		}
		s.continuity, s.haveContinuity = continuity, true
		s.appendPayload(p[start:], p[1]&0x40 != 0)
	}
	pids := make([]int, 0, len(streams))
	for pid := range streams {
		pids = append(pids, int(pid))
	}
	sort.Ints(pids)
	for _, pid := range pids {
		s := streams[uint16(pid)]
		info, tail := s.scan(s.data, final)
		if info.Profile != 0 {
			return info, nil
		}
		s.data = s.data[:copy(s.data, tail)]
	}
	return DoviInfo{}, data
}
