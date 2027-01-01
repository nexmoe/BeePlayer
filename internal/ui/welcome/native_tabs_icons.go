package welcome

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math"
	"strconv"
	"strings"
	"sync"

	"github.com/nexmoe/BeePlayer/internal/ui/theme"
)

const (
	nativeTabIconViewBox     = 24.0
	nativeTabIconScale       = 3.0
	nativeTabIconSizePx      = 72
	nativeTabIconStrokeWidth = theme.LineStrokeWidth // 1.85 on 24x24 grid
)

// Exact outline rest SVG paths extracted from BeePlayer's canonical Kubai Line icons
// in internal/ui/settings/kubaicompat/line/icons_gen.go (24x24 viewBox, round caps/joins).
var nativeTabIconPaths = map[string][]string{
	NavHome: {
		"M9.964 4.036C10.804 3.196 11.337 2.663 12 2.663C12.663 2.663 13.196 3.196 14.036 4.036L19.879 9.879C20.556 10.556 21.012 11.012 20.808 11.506C20.603 12 19.959 12 19 12L19 16.5C19 18.357 19 19.536 18.268 20.268C17.536 21 16.357 21 14.5 21L9.5 21C7.643 21 6.464 21 5.732 20.268C5 19.536 5 18.357 5 16.5L5 12C4.041 12 3.397 12 3.192 11.506C2.988 11.012 3.444 10.556 4.121 9.879Z",
		"M10 21V17.5A2 2 0 0 1 14 17.5V21",
	},
	NavAllMedia: {
		"M3 5.25C3 4.321 3 3.732 3.366 3.366C3.732 3 4.321 3 5.25 3L7.75 3C8.679 3 9.268 3 9.634 3.366C10 3.732 10 4.321 10 5.25L10 7.75C10 8.679 10 9.268 9.634 9.634C9.268 10 8.679 10 7.75 10L5.25 10C4.321 10 3.732 10 3.366 9.634C3 9.268 3 8.679 3 7.75Z",
		"M14 5.25C14 4.321 14 3.732 14.366 3.366C14.732 3 15.321 3 16.25 3L18.75 3C19.679 3 20.268 3 20.634 3.366C21 3.732 21 4.321 21 5.25L21 7.75C21 8.679 21 9.268 20.634 9.634C20.268 10 19.679 10 18.75 10L16.25 10C15.321 10 14.732 10 14.366 9.634C14 9.268 14 8.679 14 7.75Z",
		"M3 16.25C3 15.321 3 14.732 3.366 14.366C3.732 14 4.321 14 5.25 14L7.75 14C8.679 14 9.268 14 9.634 14.366C10 14.732 10 15.321 10 16.25L10 18.75C10 19.679 10 20.268 9.634 20.634C9.268 21 8.679 21 7.75 21L5.25 21C4.321 21 3.732 21 3.366 20.634C3 20.268 3 19.679 3 18.75Z",
		"M14 16.25C14 15.321 14 14.732 14.366 14.366C14.732 14 15.321 14 16.25 14L18.75 14C19.679 14 20.268 14 20.634 14.366C21 14.732 21 15.321 21 16.25L21 18.75C21 19.679 21 20.268 20.634 20.634C20.268 21 19.679 21 18.75 21L16.25 21C15.321 21 14.732 21 14.366 20.634C14 20.268 14 19.679 14 18.75Z",
	},
	NavSources: {
		"M2 6.06C2 4.797 2 3.996 2.498 3.498C2.996 3 3.797 3 5.06 3L7.602 3C8.138 3 8.521 3 8.829 3.148C9.137 3.296 9.376 3.595 9.711 4.013L10.76 5.324C10.983 5.603 11.142 5.803 11.347 5.901C11.553 6 11.808 6 12.165 6L17.05 6C19.093 6 20.389 6 21.195 6.805C22 7.611 22 8.907 22 10.95L22 15.15C22 17.565 22 19.096 21.048 20.048C20.096 21 18.565 21 16.15 21L7.85 21C5.435 21 3.904 21 2.952 20.048C2 19.096 2 17.565 2 15.15Z",
		"M6.75 10L17.25 10",
	},
	NavMe: {
		"M8 7.5A4 4 0 1 1 16 7.5A4 4 0 1 1 8 7.5Z",
		"M4.5 19.2C4.5 16.3 7.5 14.5 12 14.5C16.5 14.5 19.5 16.3 19.5 19.2C19.5 20.1 18.8 20.75 17.8 20.75L6.2 20.75C5.2 20.75 4.5 20.1 4.5 19.2Z",
	},
	NavSettings: {
		"M9.191 5.218C9.063 5.271 8.933 5.146 8.981 5.016L9.716 3.034C9.819 2.758 9.954 2.394 10.237 2.197C10.52 2 10.909 2 11.203 2L12.797 2C13.091 2 13.48 2 13.763 2.197C14.046 2.394 14.181 2.758 14.284 3.034L15.019 5.016C15.067 5.146 14.937 5.271 14.809 5.218C14.681 5.165 14.678 4.985 14.804 4.927L16.725 4.045C16.992 3.923 17.346 3.761 17.685 3.822C18.025 3.883 18.3 4.157 18.507 4.365L19.635 5.493C19.843 5.7 20.117 5.975 20.178 6.315C20.239 6.654 20.077 7.008 19.955 7.275L19.073 9.196C19.015 9.322 18.835 9.319 18.782 9.191C18.729 9.063 18.854 8.933 18.984 8.981L20.966 9.716C21.242 9.819 21.606 9.954 21.803 10.237C22 10.52 22 10.909 22 11.203L22 12.797C22 13.091 22 13.48 21.803 13.763C21.606 14.046 21.242 14.181 20.966 14.284L18.984 15.019C18.854 15.067 18.729 14.937 18.782 14.809C18.835 14.681 19.015 14.678 19.073 14.804L19.955 16.725C20.077 16.992 20.239 17.346 20.178 17.685C20.117 18.025 19.843 18.3 19.635 18.507L18.507 19.635C18.3 19.843 18.025 20.117 17.685 20.178C17.346 20.239 16.992 20.077 16.725 19.955L14.804 19.073C14.678 19.015 14.681 18.835 14.809 18.782C14.937 18.729 15.067 18.854 15.019 18.984L14.284 20.966C14.181 21.242 14.046 21.606 13.763 21.803C13.48 22 13.091 22 12.797 22L11.203 22C10.909 22 10.52 22 10.237 21.803C9.954 21.606 9.819 21.242 9.716 20.966L8.981 18.984C8.933 18.854 9.063 18.729 9.191 18.782C9.319 18.835 9.322 19.015 9.196 19.073L7.275 19.955C7.008 20.077 6.654 20.239 6.315 20.178C5.975 20.117 5.7 19.843 5.493 19.635L4.365 18.507C4.157 18.3 3.883 18.025 3.822 17.685C3.761 17.346 3.923 16.992 4.045 16.725L4.927 14.804C4.985 14.678 5.165 14.681 5.218 14.809C5.271 14.937 5.146 15.067 5.016 15.019L3.034 14.284C2.758 14.181 2.394 14.046 2.197 13.763C2 13.48 2 13.091 2 12.797L2 11.203C2 10.909 2 10.52 2.197 10.237C2.394 9.954 2.758 9.819 3.034 9.716L5.016 8.981C5.146 8.933 5.271 9.063 5.218 9.191C5.165 9.319 4.985 9.322 4.927 9.196L4.045 7.275C3.923 7.008 3.761 6.654 3.822 6.315C3.883 5.975 4.157 5.7 4.365 5.493L5.493 4.365C5.7 4.157 5.975 3.883 6.315 3.822C6.654 3.761 7.008 3.923 7.275 4.045L9.196 4.927C9.322 4.985 9.319 5.165 9.191 5.218Z",
		"M9.125 12A2.875 2.875 0 1 1 14.875 12A2.875 2.875 0 1 1 9.125 12Z",
	},
}

var (
	nativeTabIconOnce  sync.Once
	nativeTabIconCache map[string][]byte
)

// nativeTabIconPNG returns a cached 72x72 (@3x) anti-aliased alpha-template PNG
// reproducing BeePlayer's exact Kubai Line navigation icon for the given route.
func nativeTabIconPNG(nav string) []byte {
	nativeTabIconOnce.Do(func() {
		nativeTabIconCache = make(map[string][]byte, len(nativeTabIconPaths))
		for k, paths := range nativeTabIconPaths {
			nativeTabIconCache[k] = rasterizeKubaiTabIconPNG(paths, nativeTabIconSizePx, nativeTabIconStrokeWidth)
		}
	})
	if data, ok := nativeTabIconCache[nav]; ok {
		return data
	}
	return nativeTabIconCache[NavHome]
}

type iconStrokeSeg struct {
	x0, y0 float64
	dx, dy float64
	lenSq  float64
}

func newIconStrokeSeg(x0, y0, x1, y1 float64) iconStrokeSeg {
	dx, dy := x1-x0, y1-y0
	return iconStrokeSeg{
		x0:    x0,
		y0:    y0,
		dx:    dx,
		dy:    dy,
		lenSq: dx*dx + dy*dy,
	}
}

func (seg iconStrokeSeg) distSq(px, py float64) float64 {
	vx, vy := px-seg.x0, py-seg.y0
	if seg.lenSq <= 1e-12 {
		return vx*vx + vy*vy
	}
	t := (vx*seg.dx + vy*seg.dy) / seg.lenSq
	if t < 0 {
		t = 0
	} else if t > 1 {
		t = 1
	}
	cx := seg.x0 + t*seg.dx
	cy := seg.y0 + t*seg.dy
	rx, ry := px-cx, py-cy
	return rx*rx + ry*ry
}

// rasterizeKubaiTabIconPNG renders SVG stroke paths (on a 24x24 viewBox with round
// caps and joins) into a sizePx x sizePx black-RGB alpha-template PNG using exact
// segment-distance Minkowski stroke coverage and 6x6 supersampled anti-aliasing.
func rasterizeKubaiTabIconPNG(paths []string, sizePx int, strokeWidth float64) []byte {
	var segs []iconStrokeSeg
	for _, d := range paths {
		segs = append(segs, flattenSVGPathSegments(d)...)
	}

	img := image.NewNRGBA(image.Rect(0, 0, sizePx, sizePx))
	scale := float64(sizePx) / nativeTabIconViewBox
	halfW := strokeWidth * 0.5
	halfWSq := halfW * halfW
	pixDiag := (math.Sqrt2 * 0.5) / scale
	farLimit := halfW + pixDiag + 0.02
	farLimitSq := farLimit * farLimit
	nearLimit := halfW - pixDiag - 0.02
	nearLimitSq := 0.0
	if nearLimit > 0 {
		nearLimitSq = nearLimit * nearLimit
	}

	const ss = 6
	const ssCount = float64(ss * ss)
	invSS := 1.0 / float64(ss)

	minDistSq := func(x, y float64) float64 {
		best := math.Inf(1)
		for i := range segs {
			d := segs[i].distSq(x, y)
			if d < best {
				best = d
			}
		}
		return best
	}

	for py := 0; py < sizePx; py++ {
		cy := (float64(py) + 0.5) / scale
		for px := 0; px < sizePx; px++ {
			cx := (float64(px) + 0.5) / scale
			dSq := minDistSq(cx, cy)
			if dSq > farLimitSq {
				continue
			}
			var alpha uint8
			if nearLimit > 0 && dSq < nearLimitSq {
				alpha = 255
			} else {
				hits := 0
				for sy := 0; sy < ss; sy++ {
					y := (float64(py) + (float64(sy)+0.5)*invSS) / scale
					for sx := 0; sx < ss; sx++ {
						x := (float64(px) + (float64(sx)+0.5)*invSS) / scale
						if minDistSq(x, y) <= halfWSq {
							hits++
						}
					}
				}
				if hits == 0 {
					continue
				}
				alpha = uint8(math.Round(255.0 * float64(hits) / ssCount))
			}
			img.SetNRGBA(px, py, color.NRGBA{R: 0, G: 0, B: 0, A: alpha})
		}
	}

	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}

func flattenSVGPathSegments(d string) []iconStrokeSeg {
	tokens := tokenizeSVGPath(d)
	var segs []iconStrokeSeg
	var cmd byte
	var curX, curY, startX, startY float64
	i := 0
	nextFloat := func() float64 {
		if i >= len(tokens) {
			return 0
		}
		v, _ := strconv.ParseFloat(tokens[i], 64)
		i++
		return v
	}
	isCmd := func(tok string) bool {
		if len(tok) != 1 {
			return false
		}
		c := tok[0]
		return (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z')
	}

	for i < len(tokens) {
		if isCmd(tokens[i]) {
			cmd = tokens[i][0]
			i++
		}
		switch cmd {
		case 'M':
			curX, curY = nextFloat(), nextFloat()
			startX, startY = curX, curY
			cmd = 'L'
		case 'L':
			nx, ny := nextFloat(), nextFloat()
			segs = append(segs, newIconStrokeSeg(curX, curY, nx, ny))
			curX, curY = nx, ny
		case 'H':
			nx := nextFloat()
			segs = append(segs, newIconStrokeSeg(curX, curY, nx, curY))
			curX = nx
		case 'V':
			ny := nextFloat()
			segs = append(segs, newIconStrokeSeg(curX, curY, curX, ny))
			curY = ny
		case 'C':
			x1, y1 := nextFloat(), nextFloat()
			x2, y2 := nextFloat(), nextFloat()
			x3, y3 := nextFloat(), nextFloat()
			segs = appendCubicSegments(segs, curX, curY, x1, y1, x2, y2, x3, y3, 20)
			curX, curY = x3, y3
		case 'A':
			rx, ry := nextFloat(), nextFloat()
			rot := nextFloat()
			largeArc := nextFloat() != 0
			sweep := nextFloat() != 0
			nx, ny := nextFloat(), nextFloat()
			segs = appendArcSegments(segs, curX, curY, rx, ry, rot, largeArc, sweep, nx, ny)
			curX, curY = nx, ny
		case 'Z', 'z':
			if math.Hypot(startX-curX, startY-curY) > 1e-6 {
				segs = append(segs, newIconStrokeSeg(curX, curY, startX, startY))
			}
			curX, curY = startX, startY
			cmd = 0
		default:
			i++
		}
	}
	return segs
}

func tokenizeSVGPath(d string) []string {
	var out []string
	n := len(d)
	for i := 0; i < n; {
		c := d[i]
		if c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == ',' {
			i++
			continue
		}
		if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') {
			out = append(out, d[i:i+1])
			i++
			continue
		}
		start := i
		if c == '+' || c == '-' {
			i++
		}
		hasDot := false
		for i < n {
			ch := d[i]
			if ch >= '0' && ch <= '9' {
				i++
			} else if ch == '.' && !hasDot {
				hasDot = true
				i++
			} else {
				break
			}
		}
		if i > start {
			out = append(out, strings.TrimSpace(d[start:i]))
		} else {
			i++
		}
	}
	return out
}

func appendCubicSegments(segs []iconStrokeSeg, x0, y0, x1, y1, x2, y2, x3, y3 float64, steps int) []iconStrokeSeg {
	px, py := x0, y0
	for k := 1; k <= steps; k++ {
		t := float64(k) / float64(steps)
		u := 1 - t
		uu, tt := u*u, t*t
		x := uu*u*x0 + 3*uu*t*x1 + 3*u*tt*x2 + tt*t*x3
		y := uu*u*y0 + 3*uu*t*y1 + 3*u*tt*y2 + tt*t*y3
		segs = append(segs, newIconStrokeSeg(px, py, x, y))
		px, py = x, y
	}
	return segs
}

// appendArcSegments converts an SVG elliptical arc (W3C SVG 1.1 F.6.5) into line segments.
func appendArcSegments(segs []iconStrokeSeg, x1, y1, rx, ry, xAxisRotDeg float64, largeArc, sweep bool, x2, y2 float64) []iconStrokeSeg {
	if math.Hypot(x2-x1, y2-y1) < 1e-6 {
		return segs
	}
	rx, ry = math.Abs(rx), math.Abs(ry)
	if rx < 1e-6 || ry < 1e-6 {
		return append(segs, newIconStrokeSeg(x1, y1, x2, y2))
	}

	phi := xAxisRotDeg * math.Pi / 180.0
	cosPhi, sinPhi := math.Cos(phi), math.Sin(phi)
	dx2, dy2 := (x1-x2)/2.0, (y1-y2)/2.0
	x1p := cosPhi*dx2 + sinPhi*dy2
	y1p := -sinPhi*dx2 + cosPhi*dy2

	rxSq, rySq := rx*rx, ry*ry
	x1pSq, y1pSq := x1p*x1p, y1p*y1p
	lambda := x1pSq/rxSq + y1pSq/rySq
	if lambda > 1 {
		s := math.Sqrt(lambda)
		rx *= s
		ry *= s
		rxSq, rySq = rx*rx, ry*ry
	}

	num := max(0.0, rxSq*rySq-rxSq*y1pSq-rySq*x1pSq)
	den := rxSq*y1pSq + rySq*x1pSq
	coef := 0.0
	if den > 1e-12 {
		coef = math.Sqrt(num / den)
	}
	if largeArc == sweep {
		coef = -coef
	}
	cxp := coef * (rx * y1p / ry)
	cyp := coef * (-ry * x1p / rx)

	cx := cosPhi*cxp - sinPhi*cyp + (x1+x2)/2.0
	cy := sinPhi*cxp + cosPhi*cyp + (y1+y2)/2.0

	vecAngle := func(ux, uy, vx, vy float64) float64 {
		dot := ux*vx + uy*vy
		lenProd := math.Hypot(ux, uy) * math.Hypot(vx, vy)
		if lenProd < 1e-12 {
			return 0
		}
		cosA := max(-1.0, min(1.0, dot/lenProd))
		ang := math.Acos(cosA)
		if ux*vy-uy*vx < 0 {
			ang = -ang
		}
		return ang
	}

	ux, uy := (x1p-cxp)/rx, (y1p-cyp)/ry
	vx, vy := (-x1p-cxp)/rx, (-y1p-cyp)/ry
	theta1 := vecAngle(1, 0, ux, uy)
	dTheta := vecAngle(ux, uy, vx, vy)
	if !sweep && dTheta > 0 {
		dTheta -= 2 * math.Pi
	} else if sweep && dTheta < 0 {
		dTheta += 2 * math.Pi
	}

	steps := max(16, int(math.Ceil(math.Abs(dTheta)/(math.Pi/24.0))))
	px, py := x1, y1
	for k := 1; k <= steps; k++ {
		ang := theta1 + dTheta*float64(k)/float64(steps)
		ex := rx * math.Cos(ang)
		ey := ry * math.Sin(ang)
		x := cosPhi*ex - sinPhi*ey + cx
		y := sinPhi*ex + cosPhi*ey + cy
		segs = append(segs, newIconStrokeSeg(px, py, x, y))
		px, py = x, y
	}
	return segs
}
