package miniplayer

import (
	"bytes"
	"fmt"
	"image"
	"math"
	"sort"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/player"
)

const (
	meshGridW = 7
	meshGridH = 11
	meshImgW  = 42
	meshImgH  = 66
)

type vec3 struct{ x, y, z float32 }

type meshSource struct {
	l, a, b  float32
	weight   float32
	isAccent bool
}

type musicPalette struct {
	seed        uint64
	maxAllowedL float32
	sources     []meshSource
	swatches    [9]vec3
	top, bottom s.Color
}

var srgbToLinearLUT = func() [256]float32 {
	var lut [256]float32
	for i := range 256 {
		v := float64(i) / 255.0
		if v <= 0.04045 {
			lut[i] = float32(v / 12.92)
		} else {
			lut[i] = float32(math.Pow((v+0.055)/1.055, 2.4))
		}
	}
	return lut
}()

var defaultMusicPalette = func() musicPalette {
	var p musicPalette
	p.top = s.Hex("#4B3B6B")
	p.bottom = s.Hex("#1A3550")
	p.maxAllowedL = 0.56
	p.sources = []meshSource{
		{l: 0.34, a: 0.03, b: -0.07, weight: 0.52},
		{l: 0.44, a: 0.06, b: -0.05, weight: 0.28},
		{l: 0.22, a: -0.02, b: -0.04, weight: 0.20},
	}
	p.seed = 0x51a7_3c91_9e04_1234
	return p
}()

func linearToOKLab(r, g, b float32) (l, oa, ob float32) {
	ll := float32(math.Cbrt(float64(max(0, 0.4122214708*r+0.5363325363*g+0.0514459929*b))))
	mm := float32(math.Cbrt(float64(max(0, 0.2119034982*r+0.6806995451*g+0.1073969566*b))))
	ss := float32(math.Cbrt(float64(max(0, 0.0883024619*r+0.2817188376*g+0.6299787005*b))))
	l = 0.2104542553*ll + 0.7936177850*mm - 0.0040720468*ss
	oa = 1.9779984951*ll - 2.4285922050*mm + 0.4505937099*ss
	ob = 0.0259040371*ll + 0.7827717662*mm - 0.8086757660*ss
	return l, oa, ob
}

func oklabToLinearSRGB(l, a, b float32) vec3 {
	lr := l + 0.3963377774*a + 0.2158037573*b
	mr := l - 0.1055613458*a - 0.0638541728*b
	sr := l - 0.0894841775*a - 1.2914855480*b
	l3 := lr * lr * lr
	m3 := mr * mr * mr
	s3 := sr * sr * sr
	return vec3{
		x: 4.0767416621*l3 - 3.3077115913*m3 + 0.2309699292*s3,
		y: -1.2684380046*l3 + 2.6097574011*m3 - 0.3413193965*s3,
		z: -0.0041960863*l3 - 0.7034186147*m3 + 1.7076147010*s3,
	}
}

func linearToSRGB(v float32) float32 {
	if v < 0 {
		v = 0
	} else if v > 1 {
		v = 1
	}
	if v <= 0.0031308 {
		return v * 12.92
	}
	return 1.055*float32(math.Pow(float64(v), 1.0/2.4)) - 0.055
}

func oklabToGamutSRGB(l, a, b float32) vec3 {
	lin := oklabToLinearSRGB(l, a, b)
	if min(lin.x, min(lin.y, lin.z)) < 0 || max(lin.x, max(lin.y, lin.z)) > 1 {
		low, high := float32(0), float32(1)
		for range 8 {
			mid := 0.5 * (low + high)
			cand := oklabToLinearSRGB(l, a*mid, b*mid)
			if min(cand.x, min(cand.y, cand.z)) >= -0.001 && max(cand.x, max(cand.y, cand.z)) <= 1.001 {
				low = mid
			} else {
				high = mid
			}
		}
		lin = oklabToLinearSRGB(l, a*low, b*low)
	}
	return vec3{linearToSRGB(lin.x), linearToSRGB(lin.y), linearToSRGB(lin.z)}
}

func smoothstepf(edge0, edge1, x float32) float32 {
	if edge1 == edge0 {
		if x >= edge1 {
			return 1
		}
		return 0
	}
	t := (x - edge0) / (edge1 - edge0)
	if t < 0 {
		t = 0
	} else if t > 1 {
		t = 1
	}
	return t * t * (3 - 2*t)
}

func paletteForArtwork(raw []byte) musicPalette {
	if len(raw) == 0 {
		return defaultMusicPalette
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > 12_000_000 {
		return defaultMusicPalette
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return defaultMusicPalette
	}
	bounds := img.Bounds()
	w, h := bounds.Dx(), bounds.Dy()
	if w < 3 || h < 3 {
		return defaultMusicPalette
	}

	var seed uint64 = 0xcbf2_9ce4_8422_2325
	stepX := max(1, w/16)
	stepY := max(1, h/16)
	for y := 0; y < h; y += stepY {
		for x := 0; x < w; x += stepX {
			r, g, b, _ := img.At(bounds.Min.X+x, bounds.Min.Y+y).RGBA()
			seed = (seed ^ uint64(r>>8)) * 0x0000_0100_0000_01b3
			seed = (seed ^ uint64(g>>8)) * 0x0000_0100_0000_01b3
			seed = (seed ^ uint64(b>>8)) * 0x0000_0100_0000_01b3
		}
	}

	gridW, gridH := min(32, w), min(32, h)
	rawLinear := make([]vec3, gridW*gridH)
	for gy := range gridH {
		y0 := gy * h / gridH
		y1 := max(y0+1, (gy+1)*h/gridH)
		for gx := range gridW {
			x0 := gx * w / gridW
			x1 := max(x0+1, (gx+1)*w/gridW)
			var sum vec3
			var cnt float32
			for y := y0; y < y1; y++ {
				for x := x0; x < x1; x++ {
					r, g, b, a := img.At(bounds.Min.X+x, bounds.Min.Y+y).RGBA()
					if a < 1024 {
						continue
					}
					if a < 65535 {
						invA := 65535.0 / float64(a)
						r = min(65535, uint32(float64(r)*invA))
						g = min(65535, uint32(float64(g)*invA))
						b = min(65535, uint32(float64(b)*invA))
					}
					sum.x += srgbToLinearLUT[uint8(r>>8)]
					sum.y += srgbToLinearLUT[uint8(g>>8)]
					sum.z += srgbToLinearLUT[uint8(b>>8)]
					cnt++
				}
			}
			if cnt > 0 {
				rawLinear[gy*gridW+gx] = vec3{sum.x / cnt, sum.y / cnt, sum.z / cnt}
			}
		}
	}

	diffused := make([]vec3, len(rawLinear))
	copy(diffused, rawLinear)
	if w >= 48 && h >= 48 {
		horiz := make([]vec3, len(rawLinear))
		for y := range gridH {
			for x := range gridW {
				xm := max(0, x-1)
				xp := min(gridW-1, x+1)
				a, c, b := diffused[y*gridW+xm], diffused[y*gridW+x], diffused[y*gridW+xp]
				horiz[y*gridW+x] = vec3{(a.x + c.x*2 + b.x) * 0.25, (a.y + c.y*2 + b.y) * 0.25, (a.z + c.z*2 + b.z) * 0.25}
			}
		}
		for y := range gridH {
			ym := max(0, y-1)
			yp := min(gridH-1, y+1)
			for x := range gridW {
				a, c, b := horiz[ym*gridW+x], horiz[y*gridW+x], horiz[yp*gridW+x]
				diffused[y*gridW+x] = vec3{(a.x + c.x*2 + b.x) * 0.25, (a.y + c.y*2 + b.y) * 0.25, (a.z + c.z*2 + b.z) * 0.25}
			}
		}
	}

	colorSamples := make([]vec3, len(diffused))
	rawSamples := make([]vec3, len(rawLinear))
	for i, rgb := range diffused {
		l, oa, ob := linearToOKLab(rgb.x, rgb.y, rgb.z)
		colorSamples[i] = vec3{l, oa, ob}
	}
	for i, rgb := range rawLinear {
		l, oa, ob := linearToOKLab(rgb.x, rgb.y, rgb.z)
		rawSamples[i] = vec3{l, oa, ob}
	}

	dominant := extractDominantClusters(colorSamples)
	if len(dominant) == 0 {
		return defaultMusicPalette
	}

	sortedL := make([]float32, len(colorSamples))
	var sumL, sumA, sumB, sumChroma float32
	for i, c := range colorSamples {
		sortedL[i] = c.x
		sumL += c.x
		sumA += c.y
		sumB += c.z
		sumChroma += float32(math.Hypot(float64(c.y), float64(c.z)))
	}
	sort.Slice(sortedL, func(i, j int) bool { return sortedL[i] < sortedL[j] })
	p10L := sortedL[min(len(sortedL)-1, int(float32(len(sortedL)-1)*0.10))]
	p90L := sortedL[min(len(sortedL)-1, int(float32(len(sortedL)-1)*0.90))]
	rangeL := max(p90L-p10L, float32(0.14))

	inv := 1.0 / float32(max(1, len(colorSamples)))
	meanL := sumL * inv
	meanA, meanB := sumA*inv, sumB*inv
	meanChroma := float32(math.Hypot(float64(meanA), float64(meanB)))
	chromaGate := smoothstepf(0.012, 0.055, max(meanChroma, sumChroma*inv))

	if len(dominant) == 1 && chromaGate > 0.25 {
		base := dominant[0]
		dominant = []meshSource{
			{l: base.l, a: base.a, b: base.b, weight: 0.52},
			{l: min(base.l+0.14, 0.92), a: base.a * 0.95, b: base.b * 0.95, weight: 0.28},
			{l: max(base.l-0.16, 0.08), a: base.a * 0.85, b: base.b * 0.85, weight: 0.20},
		}
	}

	if accent, ok := extractSalientAccent(rawSamples, colorSamples, dominant); ok {
		dominant = append(dominant, accent)
	}

	highKey := max(meanL-0.50, 0) / 0.50
	maxCenter := float32(0.465) + 0.120*chromaGate
	rawCenter := float32(0.170) + meanL*(0.43+0.095*chromaGate) + float32(math.Pow(float64(highKey), 1.2))*0.075*chromaGate
	centerL := min(rawCenter, maxCenter)
	spreadScale := min(max(0.27/rangeL, 0.62), 0.92)
	maxClusterL := float32(0.480) + 0.122*chromaGate

	pal := musicPalette{seed: seed, maxAllowedL: maxClusterL}
	for _, cluster := range dominant {
		deltaL := (cluster.l - meanL) * spreadScale
		targetL := min(max(centerL+deltaL, 0.16), maxClusterL)
		rawC := float32(math.Hypot(float64(cluster.a), float64(cluster.b)))
		a, b := cluster.a, cluster.b
		if rawC > 1e-5 {
			boost, capC := float32(1.15), float32(0.122)
			if cluster.isAccent {
				boost, capC = 0.88, 0.082
			}
			targetC := capC * float32(math.Tanh(float64(rawC*boost/capC)))
			a *= targetC / rawC
			b *= targetC / rawC
		}
		if !cluster.isAccent && meanChroma > 0.015 {
			shadowWash := float32(0.30) * (1 - smoothstepf(0.14, 0.44, cluster.l))
			a += (meanA*1.10 - a) * shadowWash
			b += (meanB*1.10 - b) * shadowWash
		}
		weight := cluster.weight
		if !cluster.isAccent {
			weight = float32(math.Pow(float64(cluster.weight), 0.54))
		}
		pal.sources = append(pal.sources, meshSource{l: targetL, a: a, b: b, weight: weight, isAccent: cluster.isAccent})
	}

	grid := pal.evaluateGrid(0, 0)
	topRGB := grid[0]
	botRGB := grid[meshGridW*meshGridH-1]
	pal.top = s.RGB(uint8(topRGB.x*255), uint8(topRGB.y*255), uint8(topRGB.z*255))
	pal.bottom = s.RGB(uint8(botRGB.x*255), uint8(botRGB.y*255), uint8(botRGB.z*255))
	return pal
}

func extractDominantClusters(samples []vec3) []meshSource {
	if len(samples) == 0 {
		return nil
	}
	distSq := func(a, b vec3) float32 {
		dx, dy, dz := a.x-b.x, a.y-b.y, a.z-b.z
		return dx*dx + dy*dy + dz*dz
	}
	var mean vec3
	for _, s := range samples {
		mean.x += s.x
		mean.y += s.y
		mean.z += s.z
	}
	n := float32(len(samples))
	mean = vec3{mean.x / n, mean.y / n, mean.z / n}
	centers := []vec3{mean}

	var farthest vec3
	bestDist := float32(-1)
	for _, s := range samples {
		if d := distSq(s, mean); d > bestDist {
			bestDist = d
			farthest = s
		}
	}
	if bestDist >= 0 {
		centers = append(centers, farthest)
		var third vec3
		thirdDist := float32(-1)
		for _, s := range samples {
			d := min(distSq(s, centers[0]), distSq(s, centers[1]))
			if d > thirdDist {
				thirdDist = d
				third = s
			}
		}
		if distSq(third, mean) > 0.0004 {
			centers = append(centers, third)
		}
	}

	clusters := make([]meshSource, len(centers))
	for range 8 {
		sums := make([]vec3, len(centers))
		counts := make([]float32, len(centers))
		for _, s := range samples {
			bestIdx := 0
			bestD := float32(math.MaxFloat32)
			for idx, c := range centers {
				if d := distSq(s, c); d < bestD {
					bestD = d
					bestIdx = idx
				}
			}
			sums[bestIdx].x += s.x
			sums[bestIdx].y += s.y
			sums[bestIdx].z += s.z
			counts[bestIdx]++
		}
		for idx := range centers {
			if counts[idx] > 0 {
				centers[idx] = vec3{sums[idx].x / counts[idx], sums[idx].y / counts[idx], sums[idx].z / counts[idx]}
				clusters[idx] = meshSource{
					l: centers[idx].x, a: centers[idx].y, b: centers[idx].z,
					weight: counts[idx] / n,
				}
			}
		}
	}

	sort.Slice(clusters, func(i, j int) bool { return clusters[i].weight > clusters[j].weight })
	var out []meshSource
	for _, c := range clusters {
		if c.weight <= 0.03 {
			continue
		}
		dup := false
		for _, ex := range out {
			if distSq(vec3{ex.l, ex.a, ex.b}, vec3{c.l, c.a, c.b}) < 0.0009 {
				dup = true
				break
			}
		}
		if !dup {
			out = append(out, c)
		}
	}
	return out
}

func extractSalientAccent(rawSamples, diffusedSamples []vec3, clusters []meshSource) (meshSource, bool) {
	if len(rawSamples) != len(diffusedSamples) || len(rawSamples) == 0 || len(clusters) == 0 {
		return meshSource{}, false
	}
	var sum vec3
	var weightSum float32
	var count int
	for i, raw := range rawSamples {
		diff := diffusedSamples[i]
		chroma := float32(math.Hypot(float64(raw.y), float64(raw.z)))
		if chroma <= 0.085 || raw.x <= 0.16 {
			continue
		}
		minRaw := float32(math.MaxFloat32)
		for _, c := range clusters {
			da, db := raw.y-c.a, raw.z-c.b
			if d := da*da + db*db; d < minRaw {
				minRaw = d
			}
		}
		if minRaw <= 0.0055 {
			continue
		}
		blended := vec3{
			diff.x*0.62 + raw.x*0.38,
			diff.y*0.62 + raw.y*0.38,
			diff.z*0.62 + raw.z*0.38,
		}
		minBlended := float32(math.MaxFloat32)
		for _, c := range clusters {
			da, db := blended.y-c.a, blended.z-c.b
			if d := da*da + db*db; d < minBlended {
				minBlended = d
			}
		}
		if minBlended > 0.0012 {
			w := chroma * chroma
			sum.x += blended.x * w
			sum.y += blended.y * w
			sum.z += blended.z * w
			weightSum += w
			count++
		}
	}
	fraction := float32(count) / float32(len(rawSamples))
	if count < 2 || fraction < 0.002 || fraction > 0.08 || weightSum <= 0 {
		return meshSource{}, false
	}
	avg := vec3{sum.x / weightSum, sum.y / weightSum, sum.z / weightSum}
	effWeight := min(max(fraction*5.0, 0.035), 0.12)
	return meshSource{l: avg.x, a: avg.y, b: avg.z, weight: effWeight, isAccent: true}, true
}

func (p musicPalette) evaluateGrid(elapsed float64, lyricsMix float32) [meshGridW * meshGridH]vec3 {
	var out [meshGridW * meshGridH]vec3
	if len(p.sources) == 0 {
		p = defaultMusicPalette
	}
	mix := min(max(lyricsMix, 0), 1)
	phase := float32(p.seed&0xffff) * (2 * math.Pi / 65536)
	phase2 := float32((p.seed>>16)&0xffff) * (2 * math.Pi / 65536)
	dirSign := float32(1)
	if (p.seed>>32)&1 != 0 {
		dirSign = -1
	}
	t := float32(elapsed)
	a := phase + dirSign*t*0.050
	b := a + math.Pi*0.5 + 0.24*float32(math.Sin(float64(t*0.064+phase2)))
	axisX, axisY := float32(math.Cos(float64(a))), float32(math.Sin(float64(a)))
	bendX, bendY := float32(math.Cos(float64(b))), float32(math.Sin(float64(b)))
	travelA := t * 0.102
	travelB := t * 0.079
	contrast := float32(1.25) + (2.40-1.25)*mix

	mainDirs := [3][2]float32{{1.0, 0.0}, {-0.5, 0.8660254}, {-0.5, -0.8660254}}
	nonAccentCount := 0
	for _, src := range p.sources {
		if !src.isAccent {
			nonAccentCount++
		}
	}

	for gy := range meshGridH {
		py := float32(gy) / float32(meshGridH-1)
		bottomRamp := smoothstepf(0.44, 1, py)
		topSoften := 1 - 0.03*(1-smoothstepf(0, 0.22, py))
		for gx := range meshGridW {
			px := float32(gx) / float32(meshGridW-1)
			cx := (px - 0.5) * 1.85
			cy := (py - 0.5) * 2.90
			u := cx*axisX + cy*axisY + travelA
			v := cx*bendX + cy*bendY - travelB
			wave := float32(math.Sin(float64(1.55*u + 0.52*float32(math.Sin(float64(1.42*v))))))
			second := float32(math.Cos(float64(1.48*v - 0.50*float32(math.Sin(float64(1.35*u))))))

			var totalW, sumL, sumA, sumB float32
			mainIdx := 0
			var accent *meshSource
			for i := range p.sources {
				src := &p.sources[i]
				if src.isAccent {
					accent = src
					continue
				}
				dir := mainDirs[min(mainIdx, 2)]
				mainIdx++
				proj := wave*dir[0] + second*dir[1]
				if nonAccentCount == 2 && mainIdx == 2 {
					proj = -wave
				}
				w := src.weight * float32(math.Exp(float64(contrast*proj)))
				sumL += src.l * w
				sumA += src.a * w
				sumB += src.b * w
				totalW += w
			}
			var labL, labA, labB float32
			if totalW > 1e-6 {
				labL, labA, labB = sumL/totalW, sumA/totalW, sumB/totalW
			} else {
				labL, labA, labB = p.sources[0].l, p.sources[0].a, p.sources[0].b
			}
			if accent != nil {
				lobe := 0.58*float32(math.Sin(float64(1.05*u-0.85*v+phase2))) + 0.42*float32(math.Cos(float64(1.15*v+0.65*u-phase)))
				pocket := smoothstepf(0.46, 0.93, lobe) * min(accent.weight*8.5, 0.38) * (0.72 + 0.28*mix)
				if pocket > 0.001 {
					labL = labL*(1-pocket) + accent.l*pocket
					labA = labA*(1-pocket) + accent.a*pocket
					labB = labB*(1-pocket) + accent.b*pocket
				}
			}
			lShade := topSoften*(1-0.26*bottomRamp) + 0.012*second
			cShade := 1 - 0.24*bottomRamp
			finalL := min(max(labL*lShade, 0.14), p.maxAllowedL)
			out[gy*meshGridW+gx] = oklabToGamutSRGB(finalL, labA*cShade, labB*cShade)
		}
	}
	return out
}

func catmullRom(p0, p1, p2, p3, t float32) float32 {
	t2 := t * t
	t3 := t2 * t
	return 0.5 * ((2 * p1) +
		(-p0+p2)*t +
		(2*p0-5*p1+4*p2-p3)*t2 +
		(-p0+3*p1-3*p2+p3)*t3)
}

func renderMeshToRGBA(grid [meshGridW * meshGridH]vec3, dst *image.RGBA) {
	w, h := dst.Bounds().Dx(), dst.Bounds().Dy()
	sample := func(gx, gy int) vec3 {
		gx = min(max(gx, 0), meshGridW-1)
		gy = min(max(gy, 0), meshGridH-1)
		return grid[gy*meshGridW+gx]
	}
	for y := range h {
		gyf := float32(y) / float32(max(1, h-1)) * float32(meshGridH-1)
		y1 := min(int(gyf), meshGridH-2)
		ty := gyf - float32(y1)
		var rowRGB [meshGridW]vec3
		for gx := range meshGridW {
			c0, c1, c2, c3 := sample(gx, y1-1), sample(gx, y1), sample(gx, y1+1), sample(gx, y1+2)
			rowRGB[gx] = vec3{
				catmullRom(c0.x, c1.x, c2.x, c3.x, ty),
				catmullRom(c0.y, c1.y, c2.y, c3.y, ty),
				catmullRom(c0.z, c1.z, c2.z, c3.z, ty),
			}
		}
		for x := range w {
			gxf := float32(x) / float32(max(1, w-1)) * float32(meshGridW-1)
			x1 := min(int(gxf), meshGridW-2)
			tx := gxf - float32(x1)
			r0, r1, r2, r3 := rowRGB[max(0, x1-1)], rowRGB[x1], rowRGB[x1+1], rowRGB[min(meshGridW-1, x1+2)]
			r := catmullRom(r0.x, r1.x, r2.x, r3.x, tx)
			g := catmullRom(r0.y, r1.y, r2.y, r3.y, tx)
			b := catmullRom(r0.z, r1.z, r2.z, r3.z, tx)

			off := dst.PixOffset(x, y)
			dst.Pix[off+0] = uint8(min(max(r*255+0.5, 0), 255))
			dst.Pix[off+1] = uint8(min(max(g*255+0.5, 0), 255))
			dst.Pix[off+2] = uint8(min(max(b*255+0.5, 0), 255))
			dst.Pix[off+3] = 255
		}
	}
}

type musicBackdropState struct {
	img            *image.RGBA
	bmp            *ui.Bitmap
	lastSeed       uint64
	hasRealPalette bool
	prevPalette    musicPalette
	hasPrev        bool
	crossfadeStart time.Time
	lastTime       time.Time
	elapsed        float64
	lyricsMix      float32
	targetMix      float32
	mixStartTime   time.Time
	mixStartValue  float32
	hasInit        bool
}

func newMusicBackdropState() *musicBackdropState {
	img := image.NewRGBA(image.Rect(0, 0, meshImgW, meshImgH))
	return &musicBackdropState{
		img: img,
		bmp: ui.NewBitmap(img),
	}
}

func (st *musicBackdropState) paint(p *ui.Painter, r ui.Rect, pal musicPalette, isRealPalette, showsLyrics, animating bool) {
	now := p.Now()
	if !st.hasInit {
		st.hasInit = true
		st.lastSeed = pal.seed
		st.hasRealPalette = isRealPalette
		st.prevPalette = pal
		st.lastTime = now
		if showsLyrics {
			st.lyricsMix = 1
			st.targetMix = 1
		}
	}

	if pal.seed != st.lastSeed {
		if !p.ReduceMotion() && st.hasRealPalette && isRealPalette && len(st.prevPalette.sources) > 0 {
			st.hasPrev = true
			st.crossfadeStart = now
		} else {
			st.prevPalette = pal
		}
		st.lastSeed = pal.seed
		if isRealPalette {
			st.hasRealPalette = true
		}
	}

	desiredMix := float32(0)
	if showsLyrics {
		desiredMix = 1
	}
	if desiredMix != st.targetMix {
		st.mixStartValue = st.lyricsMix
		st.targetMix = desiredMix
		st.mixStartTime = now
	}
	if p.ReduceMotion() {
		st.lyricsMix = desiredMix
	} else if st.lyricsMix != st.targetMix {
		prog := float32(now.Sub(st.mixStartTime).Seconds() / 0.55)
		if prog >= 1 {
			st.lyricsMix = st.targetMix
		} else if prog > 0 {
			eased := prog * prog * (3 - 2*prog)
			st.lyricsMix = st.mixStartValue + (st.targetMix-st.mixStartValue)*eased
		}
	}

	dt := now.Sub(st.lastTime).Seconds()
	st.lastTime = now
	if animating && !p.ReduceMotion() && dt > 0 && dt < 0.5 {
		st.elapsed += dt
	}

	grid := pal.evaluateGrid(st.elapsed, st.lyricsMix)
	if st.hasPrev {
		cf := float32(now.Sub(st.crossfadeStart).Seconds() / 0.6)
		if cf >= 1 {
			st.hasPrev = false
			st.prevPalette = pal
		} else if cf > 0 {
			prevGrid := st.prevPalette.evaluateGrid(st.elapsed, st.lyricsMix)
			ease := cf * cf * (3 - 2*cf)
			for i := range grid {
				grid[i] = vec3{
					prevGrid[i].x*(1-ease) + grid[i].x*ease,
					prevGrid[i].y*(1-ease) + grid[i].y*ease,
					prevGrid[i].z*(1-ease) + grid[i].z*ease,
				}
			}
		}
	} else {
		st.prevPalette = pal
	}

	renderMeshToRGBA(grid, st.img)
	st.bmp.Update(st.img)
	p.Image(st.bmp, r, ui.FillBox)

	if !p.ReduceMotion() && (animating || st.hasPrev || st.lyricsMix != st.targetMix) {
		p.AnimationFrameRate(30)
	}
}

type musicQualityKind uint8

const (
	qualityNone musicQualityKind = iota
	qualityStandard
	qualityHigh
	qualityLossless
	qualityHiRes
)

type musicAudioQuality struct {
	kind   musicQualityKind
	badge  string
	detail string
}

func resolveMusicAudioQuality(sn player.Snapshot) musicAudioQuality {
	codec := strings.ToLower(strings.TrimSpace(sn.AudioCodec))
	format := strings.ToLower(strings.TrimSpace(sn.FileFormat))
	if codec == "" && sn.SampleRate == 0 && sn.AudioBitrate == 0 && format == "" {
		return musicAudioQuality{}
	}

	isLosslessCodec := strings.Contains(codec, "flac") ||
		strings.Contains(codec, "alac") ||
		strings.Contains(codec, "pcm") ||
		strings.Contains(codec, "wav") ||
		strings.Contains(codec, "ape") ||
		strings.Contains(codec, "tta") ||
		strings.Contains(codec, "dsd") ||
		strings.Contains(codec, "mlp") ||
		strings.Contains(codec, "truehd") ||
		strings.Contains(format, "flac")

	isHiRes := isLosslessCodec && (sn.SampleRate > 48000 || strings.Contains(codec, "s24") || strings.Contains(codec, "s32") || strings.Contains(codec, "f32") || strings.Contains(codec, "dsd"))

	var kind musicQualityKind
	var badge string
	switch {
	case isHiRes:
		kind = qualityHiRes
		badge = i18n.T("mini.qualityHiRes")
	case isLosslessCodec:
		kind = qualityLossless
		badge = i18n.T("mini.qualityLossless")
	case strings.Contains(codec, "eac3") || strings.Contains(codec, "ac3") || strings.Contains(codec, "dts"):
		kind = qualityHigh
		badge = strings.ToUpper(strings.Split(codec, "_")[0])
	case codec != "":
		kind = qualityStandard
		if sn.AudioBitrate >= 256_000 {
			kind = qualityHigh
		}
		badge = strings.ToUpper(strings.Split(codec, "_")[0])
		if len(badge) > 10 {
			badge = badge[:10]
		}
	default:
		kind = qualityStandard
		badge = strings.ToUpper(format)
	}

	var parts []string
	if codec != "" {
		parts = append(parts, strings.ToUpper(strings.Split(codec, "_")[0]))
	}
	if sn.SampleRate > 0 {
		khz := float64(sn.SampleRate) / 1000.0
		if sn.SampleRate%1000 == 0 {
			parts = append(parts, fmt.Sprintf("%.0f kHz", khz))
		} else {
			parts = append(parts, fmt.Sprintf("%.1f kHz", khz))
		}
	}
	if sn.AudioBitrate > 0 {
		parts = append(parts, fmt.Sprintf("%d kbps", sn.AudioBitrate/1000))
	}
	if sn.Channels != "" {
		parts = append(parts, sn.Channels)
	}
	return musicAudioQuality{
		kind:   kind,
		badge:  badge,
		detail: strings.Join(parts, " · "),
	}
}
