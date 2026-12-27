// Package lut reads camera transforms and indexes local LUT libraries.
package lut

import (
	"bufio"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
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

func ParseFile(path string) (LUTInfo, error) {
	f, err := os.Open(path)
	if err != nil {
		return LUTInfo{}, err
	}
	defer f.Close()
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
	return info, nil
}

// readLines keeps the scanner's 64 KiB line limit. A # inside a quoted
// title is literal. Neither a giant line nor a size declaration can force
// allocation of an entire table before we see its data.
func readLines(r io.Reader, parse func(string, []string) error) error {
	scanner := bufio.NewScanner(r)
	for n := 1; scanner.Scan(); n++ {
		s := scanner.Text()
		if n == 1 {
			s = strings.TrimPrefix(s, "\ufeff")
		}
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
		s = strings.TrimSpace(s)
		if s != "" {
			if err := parse(s, strings.Fields(s)); err != nil {
				return fmt.Errorf("line %d: %w", n, err)
			}
		}
	}
	return scanner.Err()
}

func decimal(s string) (float32, error) {
	v, err := strconv.ParseFloat(s, 32)
	if err != nil || math.IsInf(v, 0) || math.IsNaN(v) || strings.ContainsAny(s, "_xX") {
		return 0, fmt.Errorf("invalid decimal %q", s)
	}
	return float32(v), nil
}

func triple(fields []string) ([3]float32, error) {
	var rgb [3]float32
	if len(fields) != 3 {
		return rgb, fmt.Errorf("expected three numbers")
	}
	for i, s := range fields {
		v, err := decimal(s)
		if err != nil {
			return rgb, err
		}
		rgb[i] = v
	}
	return rgb, nil
}

// ParseCube reads one 1D curve or 3D cube with an optional input domain.
func ParseCube(r io.Reader) (LUTInfo, error) {
	info := LUTInfo{DomainMax: [3]float32{1, 1, 1}}
	seen := map[string]bool{}
	expected := 0
	err := readLines(r, func(line string, f []string) error {
		key := f[0]
		switch key {
		case "TITLE", "LUT_1D_SIZE", "LUT_3D_SIZE", "DOMAIN_MIN", "DOMAIN_MAX",
			"LUT_1D_INPUT_RANGE", "LUT_3D_INPUT_RANGE":
			if seen[key] || len(info.Samples) > 0 {
				return fmt.Errorf("duplicate or misplaced %s", key)
			}
			seen[key] = true
		default:
			if expected == 0 || len(info.Samples) >= expected {
				return fmt.Errorf("unexpected LUT row %q", key)
			}
			rgb, err := triple(f)
			if err != nil {
				return err
			}
			info.Samples = append(info.Samples, rgb)
			return nil
		}
		switch key {
		case "TITLE":
			title := strings.TrimSpace(line[len(key):])
			if len(title) < 2 || title[0] != '"' || title[len(title)-1] != '"' || strings.ContainsRune(title[1:len(title)-1], '"') {
				return fmt.Errorf("expected quoted TITLE")
			}
			info.Title = title[1 : len(title)-1]
		case "LUT_1D_SIZE", "LUT_3D_SIZE":
			if expected != 0 || len(f) != 2 {
				return fmt.Errorf("expected one LUT size")
			}
			limit := MaxCurveSize
			info.Dimension = 1
			if key == "LUT_3D_SIZE" {
				limit = MaxCubeSize
				info.Dimension = 3
			}
			size, err := strconv.Atoi(f[1])
			if err != nil || size < 2 || size > limit {
				return fmt.Errorf("%s must be 2..%d", key, limit)
			}
			info.Size, expected = size, size
			if info.Dimension == 3 {
				expected = size * size * size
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
			rgb, err := triple(f[1:])
			if err != nil {
				return err
			}
			if key == "DOMAIN_MIN" {
				info.DomainMin = rgb
			} else {
				info.DomainMax = rgb
			}
		}
		return nil
	})
	if err != nil {
		return LUTInfo{}, err
	}
	if expected == 0 || len(info.Samples) != expected {
		return LUTInfo{}, fmt.Errorf("missing size or incomplete table: got %d of %d samples", len(info.Samples), expected)
	}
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
	err := readLines(r, func(line string, f []string) error {
		if info.Size == 0 {
			switch f[0] {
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
				exponent, e := strconv.Atoi(f[1])
				depth, d := strconv.Atoi(f[2])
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
			for i, s := range f {
				v, err := strconv.ParseUint(s, 10, 16)
				if err != nil || i > 0 && uint16(v) <= info.Grid[i-1] {
					return fmt.Errorf("invalid input grid value %q", s)
				}
				info.Grid = append(info.Grid, uint16(v))
			}
			return nil
		}
		if len(info.Samples) == info.Size*info.Size*info.Size {
			if !footer && line == "LUT8" {
				footer = true
				return nil
			}
			if footer && !gamma && line == "gamma 1.0" {
				gamma = true
				return nil
			}
			return fmt.Errorf("unexpected data after mesh")
		}
		if len(f) != 3 {
			return fmt.Errorf("expected RGB codes")
		}
		var rgb [3]float32
		for i, s := range f {
			v, err := strconv.ParseUint(s, 10, 16)
			if err != nil || bits != 0 && v >= 1<<bits {
				return fmt.Errorf("invalid output code %q", s)
			}
			peak = max(peak, int(v))
			rgb[i] = float32(v)
		}
		info.Samples = append(info.Samples, rgb)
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
