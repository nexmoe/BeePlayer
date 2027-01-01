package lut

import (
	"bytes"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/iotest"
	"time"
)

func TestCubeDecimalPrecision(t *testing.T) {
	for _, field := range []string{
		"0", "-0", "-0.000000", "+.1", "1.", "1.e-6", "-3.125E+2", "999999999e9",
		"0.00000001", "1e-45", "3.4028234663852886e38", "1.000000059604644775390626",
		"12345678e-09", "9e-999999", "1e+000001", "00.0000123400000",
	} {
		want, err := strconv.ParseFloat(field, 32)
		if err != nil {
			t.Fatal(err)
		}
		got, err := decimal([]byte(field))
		if err != nil || math.Float32bits(got) != math.Float32bits(float32(want)) {
			t.Errorf("decimal(%q) = %v, %v, want %v", field, got, err, want)
		}
	}
	for _, field := range []string{".", "+", "-.e0", "1e-", "2.3e+e2", "1..0", "NaN", "Inf", "1_000", "0X1P0", "1e39"} {
		if _, err := decimal([]byte(field)); err == nil {
			t.Errorf("accepted %q", field)
		}
	}
	// Check every byte position in the fixed-width path, including bytes
	// outside ASCII that must never be interpreted as a digit or a dot.
	for i := range 8 {
		field := []byte("9.123456")
		for b := range 256 {
			field[i] = byte(b)
			got, ok := fixedSix(field)
			valid := i == 1 && b == '.' || i != 1 && b >= '0' && b <= '9'
			if ok != valid {
				t.Fatalf("fixedSix(%q) accepted=%v", field, ok)
			}
			if valid {
				want, err := strconv.ParseFloat(string(field), 32)
				if err != nil || got != float32(want) {
					t.Fatalf("fixedSix(%q) = %v, want %v", field, got, want)
				}
			}
		}
	}
}

func TestLUTRowBoundaries(t *testing.T) {
	table := "LUT_1D_SIZE 2\n0.125000 1.000000 2.900001\n-.25\u2003+1e-3\t2. # white\n"
	for _, text := range []string{table, "\ufeff" + strings.ReplaceAll(table, "\n", "\r\n")} {
		got, err := ParseCube(iotest.OneByteReader(strings.NewReader(text)))
		if err != nil || got.Samples[0] != [3]float32{.125, 1, 2.900001} || got.Samples[1] != [3]float32{-.25, .001, 2} {
			t.Fatalf("mixed rows: %+v, %v", got, err)
		}
	}
	for _, bad := range []string{"65536", "99999999999999999999", "+1", "0xFF", "1_0"} {
		if _, err := Parse3DL(strings.NewReader(strings.Replace(mesh, "4095", bad, 1))); err == nil {
			t.Errorf("accepted output %q", bad)
		}
	}
	if _, err := ParseCube(strings.NewReader("LUT_3D_SIZE 129\n")); err == nil {
		t.Fatal("accepted empty large table")
	}
}

func TestParseFileLRU(t *testing.T) {
	root := t.TempDir()
	load := func(i int) *[3]float32 {
		t.Helper()
		info, err := ParseFile(filepath.Join(root, fmt.Sprintf("%d.3dl", i)))
		if err != nil {
			t.Fatal(err)
		}
		return &info.Samples[0]
	}
	for i := range 17 {
		if err := os.WriteFile(filepath.Join(root, fmt.Sprintf("%d.3dl", i)), []byte(mesh), 0600); err != nil {
			t.Fatal(err)
		}
	}
	first, second := load(0), load(1)
	for i := 2; i < 16; i++ {
		load(i)
	}
	load(0)
	load(16)
	if load(0) != first || load(1) == second {
		t.Fatal("cache did not evict the least recently used table")
	}
}

func TestParseFileValidation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "input.cube")
	stamp := time.Unix(1700000000, 0)
	write := func(text string, mod time.Time) LUTInfo {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, mod, mod); err != nil {
			t.Fatal(err)
		}
		info, err := ParseFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return info
	}
	first := write(cube, stamp)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			info, err := ParseFile(path)
			if err != nil || &info.Samples[0] != &first.Samples[0] {
				t.Error("cache missed unchanged file", err)
			}
		})
	}
	wg.Wait()
	stamp = stamp.Add(time.Minute)
	if updated := write(strings.Replace(cube, "0 0 0", "1 0 0", 1), stamp); updated.Samples[0][0] != 1 {
		t.Fatal("mtime change was missed")
	}
	if resized := write("TITLE \"Updated\"\n"+cube, stamp); resized.Title != "Updated" {
		t.Fatal("size change was missed")
	}
	if err := os.Rename(path, path+".old"); err != nil {
		t.Fatal(err)
	}
	if replaced := write("TITLE \"Another\"\n"+cube, stamp); replaced.Title != "Another" {
		t.Fatal("same-size replacement was missed")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err := ParseFile(path); !os.IsNotExist(err) {
		t.Fatalf("deleted file returned %v", err)
	}
}

func benchmarkCube(size int) []byte {
	var data bytes.Buffer
	data.Grow(size*size*size*27 + 32)
	fmt.Fprintf(&data, "LUT_3D_SIZE %d\n", size)
	values := make([]string, size)
	for i := range values {
		values[i] = fmt.Sprintf("%.6f", float64(i)/float64(size-1))
	}
	for _, blue := range values {
		for _, green := range values {
			for _, red := range values {
				data.WriteString(red)
				data.WriteByte(' ')
				data.WriteString(green)
				data.WriteByte(' ')
				data.WriteString(blue)
				data.WriteByte('\n')
			}
		}
	}
	return data.Bytes()
}

func benchmarkParseCube(b *testing.B, size int) {
	data := benchmarkCube(size)
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	for b.Loop() {
		if _, err := ParseCube(bytes.NewReader(data)); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkParseCube33(b *testing.B) { benchmarkParseCube(b, 33) }
func BenchmarkParseCube65(b *testing.B) { benchmarkParseCube(b, 65) }

func BenchmarkParseFileCached65(b *testing.B) {
	path := filepath.Join(b.TempDir(), "identity.cube")
	if err := os.WriteFile(path, benchmarkCube(65), 0600); err != nil {
		b.Fatal(err)
	}
	if _, err := ParseFile(path); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		if _, err := ParseFile(path); err != nil {
			b.Fatal(err)
		}
	}
}
