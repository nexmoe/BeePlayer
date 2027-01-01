// Package lut reads camera transforms and indexes local LUT libraries.
package lut

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
)

// LUTInfo holds one curve or cube. Samples use red-fastest order and can
// extend beyond [0,1]. Grid contains the optional 3dl input code values.
type LUTInfo struct {
	Title                string
	Dimension, Size      int
	DomainMin, DomainMax [3]float32
	Samples              [][3]float32
	Grid                 []uint16
}

// Input bounds also apply when embedding a table into a shader.
const (
	MaxCurveSize = 65536
	MaxCubeSize  = 129
)

type cachedLUT struct {
	path string
	stat os.FileInfo
	info LUTInfo
}

// Keep the most recent file first. Limit samples as well as entry count so
// browsing a directory of 129-cubes cannot pin hundreds of MiB.
var fileCache struct {
	sync.Mutex
	files   []*cachedLUT
	samples int
}

func sameFile(a, b os.FileInfo) bool {
	return a.Size() == b.Size() && a.ModTime().Equal(b.ModTime()) && os.SameFile(a, b)
}

func lookupFile(path string, stat os.FileInfo) (LUTInfo, bool) {
	fileCache.Lock()
	defer fileCache.Unlock()
	for i, entry := range fileCache.files {
		if entry.path == path && sameFile(entry.stat, stat) {
			copy(fileCache.files[1:i+1], fileCache.files[:i])
			fileCache.files[0] = entry
			return entry.info, true
		}
	}
	return LUTInfo{}, false
}

func cacheFile(path string, stat os.FileInfo, info LUTInfo) {
	const maxFiles, maxSamples = 16, (64 << 20) / 12
	if cap(info.Samples) > maxSamples {
		return
	}
	fileCache.Lock()
	defer fileCache.Unlock()
	files := fileCache.files
	for i, entry := range files {
		if entry.path == path {
			fileCache.samples -= cap(entry.info.Samples)
			files = slices.Delete(files, i, i+1)
			break
		}
	}
	fileCache.samples += cap(info.Samples)
	for len(files) >= maxFiles || fileCache.samples > maxSamples {
		last := len(files) - 1
		fileCache.samples -= cap(files[last].info.Samples)
		files[last] = nil
		files = files[:last]
	}
	files = append(files, nil)
	copy(files[1:], files)
	files[0] = &cachedLUT{path, stat, info}
	fileCache.files = files
}

// ParseFile shares immutable Samples and Grid slices across loads of the same
// file. Callers editing a table must clone those slices before writing to them.
func ParseFile(path string) (LUTInfo, error) {
	stat, err := os.Stat(path)
	if err == nil && stat.Mode().IsRegular() {
		if info, ok := lookupFile(path, stat); ok {
			return info, nil
		}
	}
	f, err := os.Open(path)
	if err != nil {
		return LUTInfo{}, err
	}
	defer f.Close()
	before, _ := f.Stat()
	var info LUTInfo
	switch strings.ToLower(filepath.Ext(path)) {
	case ".cube":
		info, err = ParseCube(f)
	case ".3dl":
		info, err = Parse3DL(f)
	default:
		return LUTInfo{}, fmt.Errorf("unsupported LUT %q", path)
	}
	if err != nil {
		return LUTInfo{}, fmt.Errorf("%s: %w", path, err)
	}
	if before != nil && before.Mode().IsRegular() {
		if after, err := f.Stat(); err == nil && sameFile(before, after) {
			cacheFile(path, after, info)
		}
	}
	return info, nil
}

// Scan a block of complete lines at a time. An incomplete line stays with
// Scanner, which still enforces its default 64 KiB limit.
func scanLines(data []byte, atEOF bool) (int, []byte, error) {
	if atEOF && len(data) > 0 {
		return len(data), data, nil
	}
	if n := bytes.LastIndexByte(data, '\n') + 1; n > 0 {
		return n, data[:n], nil
	}
	return 0, nil, nil
}

// A cube can consume complete fixed-width rows directly from a block.
// Anything else (including CRLF, comments and mixed precision) goes through parse.
type cubeRows struct {
	expected int
	samples  [][3]float32
}

func readLines(r io.Reader, cube *cubeRows, parse func([]byte) error) error {
	scanner := bufio.NewScanner(r)
	scanner.Split(scanLines)
	n := 0
	for scanner.Scan() {
		block := scanner.Bytes()
		if n == 0 {
			block = bytes.TrimPrefix(block, []byte("\ufeff"))
		}
		for len(block) > 0 {
			n++
			if cube != nil && len(block) >= 27 && block[26] == '\n' && block[8] == ' ' && block[17] == ' ' &&
				len(cube.samples) < cube.expected {
				red, rOK := fixedSix(block)
				green, gOK := fixedSix(block[9:])
				blue, bOK := fixedSix(block[18:])
				if rOK && gOK && bOK {
					cube.samples = appendSample(cube.samples, cube.expected, [3]float32{red, green, blue})
					block = block[27:]
					continue
				}
			}
			line := block
			if i := bytes.IndexByte(block, '\n'); i >= 0 {
				line, block = block[:i], block[i+1:]
			} else {
				block = nil
			}
			if err := parse(line); err != nil {
				return fmt.Errorf("line %d: %w", n, err)
			}
		}
	}
	return scanner.Err()
}

func trimLine(s []byte) []byte {
	// A # inside a quoted title is literal.
	if bytes.IndexByte(s, '#') >= 0 {
		quoted := false
		for i, c := range s {
			if c == '"' {
				quoted = !quoted
			}
			if c == '#' && !quoted {
				s = s[:i]
				break
			}
		}
	}
	return bytes.TrimSpace(s)
}

// Grow only as rows arrive, with a small first block even for a 129-cube.
// Stop at the exact sample count to avoid retaining unused cache capacity.
func appendSample(samples [][3]float32, expected int, rgb [3]float32) [][3]float32 {
	if len(samples) == cap(samples) {
		n := expected
		if len(samples) == 0 {
			n = min(4096, expected)
		} else if expected > 10*len(samples) {
			n = 8 * len(samples)
		}
		next := make([][3]float32, len(samples), n)
		copy(next, samples)
		samples = next
	}
	return append(samples, rgb)
}

var powersOfTen = [...]float64{1, 10, 100, 1e3, 1e4, 1e5, 1e6, 1e7, 1e8, 1e9}

// Up to nine digits and a small decimal shift fit exactly as integers in
// float64. For division the remaining factor 5^9 is small enough to round
// safely to float32. Let strconv handle longer mantissas and extreme exponents.
func decimal(s []byte) (float32, error) {
	i := 0
	negative := s[0] == '-'
	if negative || s[0] == '+' {
		i++
	}
	start := i
	var mantissa uint32
	for i < len(s) && s[i]-'0' <= 9 {
		mantissa = 10*mantissa + uint32(s[i]-'0')
		i++
	}
	digits, exp := i-start, 0
	if i < len(s) && s[i] == '.' {
		i++
		point := i
		for i < len(s) && s[i]-'0' <= 9 {
			mantissa = 10*mantissa + uint32(s[i]-'0')
			i++
		}
		digits += i - point
		exp = point - i
	}
	if i < len(s) && (s[i] == 'e' || s[i] == 'E') {
		i++
		minus := i < len(s) && s[i] == '-'
		if minus || i < len(s) && s[i] == '+' {
			i++
		}
		if i == len(s) || s[i]-'0' > 9 {
			return 0, fmt.Errorf("invalid decimal %q", s)
		}
		shift := 0
		for i < len(s) && s[i]-'0' <= 9 && shift < 100 {
			shift = shift*10 + int(s[i]-'0')
			i++
		}
		if minus {
			shift = -shift
		}
		exp += shift
	}
	if i == len(s) && digits > 0 && digits <= 9 && exp >= -9 && exp <= 9 {
		v := float64(mantissa)
		if negative {
			v = -v
		}
		if exp < 0 {
			v /= powersOfTen[-exp]
		} else if exp > 0 {
			v *= powersOfTen[exp]
		}
		return float32(v), nil
	}
	v, err := strconv.ParseFloat(string(s), 32)
	if err != nil || math.IsInf(v, 0) || math.IsNaN(v) || bytes.ContainsAny(s, "_xX") {
		return 0, fmt.Errorf("invalid decimal %q", s)
	}
	return float32(v), nil
}

func triple(line []byte) ([3]float32, error) {
	var rgb [3]float32
	i := 0
	for s := range bytes.FieldsSeq(line) {
		if i == len(rgb) {
			return rgb, fmt.Errorf("expected three numbers")
		}
		v, err := decimal(s)
		if err != nil {
			return rgb, err
		}
		rgb[i] = v
		i++
	}
	if i != len(rgb) {
		return rgb, fmt.Errorf("expected three numbers")
	}
	return rgb, nil
}

// Many exporters write exactly d.dddddd per channel. XOR with the template
// turns ASCII digits into 0..9 and the decimal point into zero. Adding 0x76
// sets the high bit of any lane above 9 (or it was already set).
func fixedSix(field []byte) (float32, bool) {
	x := binary.LittleEndian.Uint64(field) ^ 0x3030303030302e30
	if x&0xff00 != 0 || (x|(x+0x7676767676767676))&0x8080808080808080 != 0 {
		return 0, false
	}
	// Combine adjacent digits in parallel, skipping the decimal point.
	pairs := (x*10+x>>8)&0x00ff00ff00ff0000 | x&0xff
	quads := (pairs*100 + pairs>>16) & 0x0000ffff0000ffff
	// Seven digits fit exactly in a float32 before the single rounding step.
	return float32(uint32(quads)*10000+uint32(quads>>32)) / 1e6, true
}

// ParseCube reads one 1D curve or 3D cube with an optional input domain.
func ParseCube(r io.Reader) (LUTInfo, error) {
	info := LUTInfo{DomainMax: [3]float32{1, 1, 1}}
	seen := map[string]bool{}
	var rows cubeRows
	err := readLines(r, &rows, func(line []byte) error {
		line = trimLine(line)
		if len(line) == 0 {
			return nil
		}
		if line[0] != 'T' && line[0] != 'L' && line[0] != 'D' {
			if len(rows.samples) >= rows.expected {
				return fmt.Errorf("unexpected LUT row %q", bytes.Fields(line)[0])
			}
			rgb, err := triple(line)
			if err != nil {
				return err
			}
			rows.samples = appendSample(rows.samples, rows.expected, rgb)
			return nil
		}
		f := bytes.Fields(line)
		key := string(f[0])
		if seen[key] || len(rows.samples) > 0 {
			return fmt.Errorf("duplicate or misplaced %s", key)
		}
		seen[key] = true
		switch key {
		case "TITLE":
			title := bytes.TrimSpace(line[len(key):])
			if len(title) < 2 || title[0] != '"' || title[len(title)-1] != '"' || bytes.IndexByte(title[1:len(title)-1], '"') >= 0 {
				return fmt.Errorf("expected quoted TITLE")
			}
			info.Title = string(title[1 : len(title)-1])
		case "LUT_1D_SIZE", "LUT_3D_SIZE":
			if rows.expected != 0 || len(f) != 2 {
				return fmt.Errorf("expected one LUT size")
			}
			limit := MaxCurveSize
			info.Dimension = 1
			if key == "LUT_3D_SIZE" {
				limit = MaxCubeSize
				info.Dimension = 3
			}
			size, err := strconv.Atoi(string(f[1]))
			if err != nil || size < 2 || size > limit {
				return fmt.Errorf("%s must be 2..%d", key, limit)
			}
			info.Size, rows.expected = size, size
			if info.Dimension == 3 {
				rows.expected = size * size * size
			}
		case "LUT_1D_INPUT_RANGE", "LUT_3D_INPUT_RANGE":
			if len(f) != 3 || !seen[strings.TrimSuffix(key, "INPUT_RANGE")+"SIZE"] || seen["DOMAIN_MIN"] || seen["DOMAIN_MAX"] {
				return fmt.Errorf("invalid or conflicting %s", key)
			}
			lo, err := decimal(f[1])
			if err != nil {
				return err
			}
			hi, err := decimal(f[2])
			if err != nil {
				return err
			}
			info.DomainMin, info.DomainMax = [3]float32{lo, lo, lo}, [3]float32{hi, hi, hi}
			seen["DOMAIN_MIN"], seen["DOMAIN_MAX"] = true, true
		case "DOMAIN_MIN", "DOMAIN_MAX":
			rgb, err := triple(line[len(key):])
			if err != nil {
				return err
			}
			if key == "DOMAIN_MIN" {
				info.DomainMin = rgb
			} else {
				info.DomainMax = rgb
			}
		default:
			return fmt.Errorf("unexpected LUT row %q", key)
		}
		return nil
	})
	if err != nil {
		return LUTInfo{}, err
	}
	if rows.expected == 0 || len(rows.samples) != rows.expected {
		return LUTInfo{}, fmt.Errorf("missing size or incomplete table: got %d of %d samples", len(rows.samples), rows.expected)
	}
	info.Samples = rows.samples
	for i, v := range info.DomainMin {
		if v >= info.DomainMax[i] || info.DomainMax[i]-v > math.MaxFloat32 {
			return LUTInfo{}, fmt.Errorf("empty or inverted domain on channel %d", i)
		}
	}
	return info, nil
}

// Parse3DL reads integer Flame and Lustre meshes. The grid specifies the
// input knots. Without a Mesh output depth, infer the smallest conventional
// encoding that can hold every output code.
func Parse3DL(r io.Reader) (LUTInfo, error) {
	info := LUTInfo{Dimension: 3, DomainMax: [3]float32{1, 1, 1}}
	var header, footer, gamma bool
	var size, bits, peak int
	err := readLines(r, nil, func(line []byte) error {
		line = trimLine(line)
		if len(line) == 0 {
			return nil
		}
		if info.Size == 0 {
			f := bytes.Fields(line)
			switch string(f[0]) {
			case "3DMESH":
				if header || size != 0 || len(f) != 1 {
					return fmt.Errorf("invalid 3DMESH header")
				}
				header = true
				return nil
			case "Mesh":
				if size != 0 || len(f) != 3 {
					return fmt.Errorf("invalid Mesh header")
				}
				exponent, e := strconv.Atoi(string(f[1]))
				depth, d := strconv.Atoi(string(f[2]))
				if e != nil || d != nil || exponent < 0 || exponent > 7 || depth < 1 || depth > 16 {
					return fmt.Errorf("invalid mesh dimensions")
				}
				size, bits = (1<<exponent)+1, depth
				return nil
			}
			if len(f) < 2 || len(f) > MaxCubeSize || size != 0 && size != len(f) {
				return fmt.Errorf("invalid input grid length %d", len(f))
			}
			info.Size = len(f)
			info.Grid = make([]uint16, len(f))
			for i, s := range f {
				v, err := strconv.ParseUint(string(s), 10, 16)
				if err != nil || i > 0 && uint16(v) <= info.Grid[i-1] {
					return fmt.Errorf("invalid input grid value %q", s)
				}
				info.Grid[i] = uint16(v)
			}
			return nil
		}
		expected := info.Size * info.Size * info.Size
		if len(info.Samples) == expected {
			if !footer && string(line) == "LUT8" {
				footer = true
				return nil
			}
			if footer && !gamma && string(line) == "gamma 1.0" {
				gamma = true
				return nil
			}
			return fmt.Errorf("unexpected data after mesh")
		}
		var rgb [3]float32
		i := 0
		for s := range bytes.FieldsSeq(line) {
			if i == len(rgb) {
				return fmt.Errorf("expected RGB codes")
			}
			v := 0
			for _, c := range s {
				v = v*10 + int(c-'0')
				if c-'0' > 9 || v > math.MaxUint16 {
					return fmt.Errorf("invalid output code %q", s)
				}
			}
			if bits != 0 && v >= 1<<bits {
				return fmt.Errorf("invalid output code %q", s)
			}
			peak = max(peak, v)
			rgb[i] = float32(v)
			i++
		}
		if i != len(rgb) {
			return fmt.Errorf("expected RGB codes")
		}
		info.Samples = appendSample(info.Samples, expected, rgb)
		return nil
	})
	if err != nil {
		return LUTInfo{}, err
	}
	n := info.Size
	if n == 0 || len(info.Samples) != n*n*n {
		return LUTInfo{}, fmt.Errorf("incomplete 3dl mesh: got %d samples", len(info.Samples))
	}
	if bits == 0 {
		bits = 8
		for peak >= 1<<bits {
			bits += 2
		}
	}
	scale := float32((int(1) << bits) - 1)
	// 3dl stores blue fastest. Transpose red and blue axes in place.
	for i := range info.Samples {
		blue, green, red := i%n, i/n%n, i/(n*n)
		j := (blue*n+green)*n + red
		if i < j {
			info.Samples[i], info.Samples[j] = info.Samples[j], info.Samples[i]
		}
		for c := range info.Samples[i] {
			info.Samples[i][c] /= scale
		}
	}
	return info, nil
}
