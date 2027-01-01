// Ported verbatim from github.com/yetone/alma/desktop-native/internal/app (MIT License).
// Sources: chatview_orb.go, w5_activity.go, y2_orb.go, p3_animclock.go.

package agentpane

import (
	"math"
	"sync"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// almaOrbKind identifies each of Alma's 6 native 3D dotted loading orbs.
type almaOrbKind int

const (
	almaOrbThinking   almaOrbKind = iota // cvOrbDraw: 3D solving Rubik dotted globe
	almaOrbFollowing                     // w5OrbitsDraw: 3 tilted orbital rings with orbiting particles
	almaOrbSearching                     // y2OrbGlobe: scanning meridian globe
	almaOrbSkills                        // y2OrbMorph: circle -> triangle -> square morphing dotted outline
	almaOrbTools                         // y2OrbWeb: connecting constellation web
	almaOrbCompacting                    // y2OrbBraid: three plaiting strands around a ghost sphere
	almaOrbKindCount
)

func (k almaOrbKind) String() string {
	switch k {
	case almaOrbThinking:
		return "thinking"
	case almaOrbFollowing:
		return "following"
	case almaOrbSearching:
		return "searching"
	case almaOrbSkills:
		return "skills"
	case almaOrbTools:
		return "tools"
	case almaOrbCompacting:
		return "compacting"
	default:
		return "thinking"
	}
}

// ---- Shared animation clock (p3_animclock.go) ----

const (
	almaAnimClockFPS = 25
	almaClockTick    = time.Second / almaAnimClockFPS
)

var (
	almaClockMu    sync.Mutex
	almaClockEpoch time.Time
)

// almaClockSince returns nanoseconds elapsed since the shared animation clock's
// origin so all orbs, shimmers, and cursors advance in phase.
func almaClockSince(now time.Time) int64 {
	almaClockMu.Lock()
	defer almaClockMu.Unlock()
	if almaClockEpoch.IsZero() || now.Before(almaClockEpoch) {
		almaClockEpoch = now
	}
	return int64(now.Sub(almaClockEpoch))
}

// almaFillCircle paints an anti-aliased GPU circle centered at (cx, cy) with
// radius rad in MyGo v1.0.
func almaFillCircle(pt *ui.Painter, cx, cy, rad float32, col s.Color) {
	if rad <= 0 {
		return
	}
	pt.Fill(ui.Rect{X: cx - rad, Y: cy - rad, W: rad * 2, H: rad * 2}, col, rad)
}

// almaOrbTime returns the orb's phase time and schedules the next 25fps frame
// unless animations are disabled or reduced motion is active.
func almaOrbTime(pt *ui.Painter, speed float64, disableAnim bool) float64 {
	if disableAnim || pt.ReduceMotion() {
		// Deterministic non-zero showcase pose with zero frame requests.
		return 1.25 * speed
	}
	pt.AnimationFrameRate(almaAnimClockFPS)
	return float64(almaClockSince(pt.Now())) / float64(time.Second) * speed
}

type almaOrbPaintFn func(pt *ui.Painter, r ui.Rect, dark bool, disableAnim bool)

var almaOrbPainters = [almaOrbKindCount]almaOrbPaintFn{
	almaOrbThinking:   almaOrbRubikDraw,
	almaOrbFollowing:  almaOrbOrbitsDraw,
	almaOrbSearching:  almaOrbGlobeDraw,
	almaOrbSkills:     almaOrbMorphDraw,
	almaOrbTools:      almaOrbWebDraw,
	almaOrbCompacting: almaOrbBraidDraw,
}

// Pre-bound draw callbacks [kind][dark][disableAnim] so frames allocate nothing.
var almaOrbDraws = func() (d [almaOrbKindCount][2][2]func(pt *ui.Painter, r ui.Rect)) {
	for k := range d {
		paint := almaOrbPainters[k]
		for dark := range 2 {
			for still := range 2 {
				isDark := dark == 1
				isStill := still == 1
				d[k][dark][still] = func(pt *ui.Painter, r ui.Rect) {
					paint(pt, r, isDark, isStill)
				}
			}
		}
	}
	return
}()

// renderAlmaLoadingOrb renders one of Alma's 6 3D dotted loading orbs at
// cssSize DIPs with 80% opacity, painting entirely from stack arrays.
func renderAlmaLoadingOrb(kind almaOrbKind, cssSize float32, dark bool, disableAnim bool) ui.Element {
	if kind < 0 || kind >= almaOrbKindCount {
		kind = almaOrbThinking
	}
	if cssSize <= 0 {
		cssSize = 16
	}
	di, si := 0, 0
	if dark {
		di = 1
	}
	if disableAnim {
		si = 1
	}
	return ui.Box().
		Label("Alma orb "+kind.String()).
		Style(
			s.Width(cssSize),
			s.Height(cssSize),
			s.NoShrink(true),
			s.Opacity(0.8),
		).
		Draw(almaOrbDraws[kind][di][si])
}

// ---- 1. Thinking: Solving Rubik Dotted Globe (chatview_orb.go) ----

const (
	almaRubikN       = 20.0
	almaRubikSpeed   = 1.95
	almaRubikRings   = 4
	almaRubikLon     = 12
	almaRubikMoves   = 14
	almaRubikRBase   = 1.14
	almaRubikRDepth  = 3.23
	almaRubikRActive = 0.57
	almaRubikInkFar  = 0.62
	almaRubikInkSpan = 0.54
	almaRubikRMin    = 0.3
	almaRubikDots    = 30 // 1 + 8 + 12 + 8 + 1
	almaRubikStep    = 0.42
	almaRubikPause   = 1.2
)

type almaRubikMove struct {
	axis   int
	lo, hi float64
	ang    float64
}

var (
	almaRubikMoveSet = almaRubikMakeMoves()
	almaRubikRS      = math.Pow(almaRubikN/300, 0.6)
)

func almaOrbHash(o, n float64) float64 {
	v := math.Sin(o*12.9898+n*78.233) * 43758.5453
	return v - math.Floor(v)
}

func almaRubikMakeMoves() [almaRubikMoves]almaRubikMove {
	var m [almaRubikMoves]almaRubikMove
	for i := range m {
		sf := float64(i)
		axis := min(2, int(math.Floor(almaOrbHash(sf, 2.3)*3)))
		lo := -1 + 0.5*math.Min(3, math.Floor(almaOrbHash(sf, 5.9)*4))
		sign := -1.0
		if almaOrbHash(sf, 7.7) < 0.5 {
			sign = 1
		}
		m[i] = almaRubikMove{axis: axis, lo: lo, hi: lo + 0.5, ang: sign * math.Pi / 2}
	}
	return m
}

type almaRubikDot struct {
	x, y, z, r, white float64
}

// almaOrbRubikDraw is Alma's cvOrbDraw: 3D dotted Rubik solving cube globe.
func almaOrbRubikDraw(pt *ui.Painter, r ui.Rect, dark bool, disableAnim bool) {
	sv := almaOrbTime(pt, almaRubikSpeed, disableAnim)
	scale := float64(r.W) / almaRubikN

	const half = almaRubikN / 2
	const rad = half * 0.82
	pitch := 0.35 + 0.1*math.Sin(sv*0.9)
	sinN, cosN := math.Sin(pitch), math.Cos(pitch)
	sinO, cosO := math.Sin(sv*0.55), math.Cos(sv*0.55)

	var amount [almaRubikMoves]float64
	active := -1
	total := 2*almaRubikMoves*almaRubikStep + almaRubikPause
	e := math.Mod(sv, total)
	if e < 2*almaRubikMoves*almaRubikStep {
		l := int(math.Floor(e / almaRubikStep))
		v := (e - float64(l)*almaRubikStep) / almaRubikStep
		x := 1 - math.Pow(1-math.Min(1, v/0.7), 3)
		if l < almaRubikMoves {
			for g := 0; g < l; g++ {
				amount[g] = 1
			}
			amount[l], active = x, l
		} else {
			g := 2*almaRubikMoves - 1 - l
			for u := 0; u < g; u++ {
				amount[u] = 1
			}
			amount[g], active = 1-x, g
		}
	}

	var dots [almaRubikDots]almaRubikDot
	n := 0
	for k := 0; k <= almaRubikRings; k++ {
		D := -math.Pi/2 + float64(k)/almaRubikRings*math.Pi
		ci, di := math.Cos(D), math.Sin(D)
		cnt := max(1, int(math.Round(math.Abs(ci)*almaRubikLon)))
		for q := 0; q < cnt && n < almaRubikDots; q++ {
			f := float64(q) / float64(cnt) * 2 * math.Pi
			a, t, z := ci*math.Cos(f), di, ci*math.Sin(f)
			hot := false
			for m := range almaRubikMoveSet {
				if amount[m] <= 0 {
					continue
				}
				mv := &almaRubikMoveSet[m]
				v := z
				switch mv.axis {
				case 0:
					v = a
				case 1:
					v = t
				}
				if v < mv.lo || v >= mv.hi {
					continue
				}
				if m == active {
					hot = true
				}
				ang := mv.ang * amount[m]
				cs, sn := math.Cos(ang), math.Sin(ang)
				switch mv.axis {
				case 0:
					t, z = t*cs-z*sn, t*sn+z*cs
				case 1:
					a, z = a*cs+z*sn, -a*sn+z*cs
				default:
					a, t = a*cs-t*sn, a*sn+t*cs
				}
			}
			g := a*cosO + z*sinO
			u := -a*sinO + z*cosO
			h := t*cosN - u*sinN
			R := t*sinN + u*cosN
			I := (R + 1) / 2
			rr := almaRubikRBase + almaRubikRDepth*I
			w := almaRubikInkFar - almaRubikInkSpan*I
			if hot {
				rr += almaRubikRActive
				w -= 0.14
			}
			dots[n] = almaRubikDot{x: half + g*rad, y: half - h*rad, z: R, r: rr * almaRubikRS, white: w}
			n++
		}
	}
	// Far to near insertion sort.
	for i := 1; i < n; i++ {
		for j := i; j > 0 && dots[j].z < dots[j-1].z; j-- {
			dots[j], dots[j-1] = dots[j-1], dots[j]
		}
	}
	for i := 0; i < n; i++ {
		d := &dots[i]
		w := math.Min(1, math.Max(0, d.white))
		if dark {
			w = 1 - w
		}
		g := uint8(math.Round(w * 255))
		drad := math.Max(almaRubikRMin, d.r) * scale
		cx, cy := float64(r.X)+d.x*scale, float64(r.Y)+d.y*scale
		almaFillCircle(pt, float32(cx), float32(cy), float32(drad), s.RGB(g, g, g))
	}
}

// ---- 2. Following the thread: Tilted Orbital Rings (w5_activity.go) ----

const (
	almaOrbitsN      = 20.0
	almaOrbitsSpeed  = 3.9
	almaOrbitsCount  = 3
	almaOrbitsGhosts = 10
	almaOrbitsParts  = 3
	almaOrbitsGhostR = 0.9 * 2.4
	almaOrbitsGhostA = 0.5
	almaOrbitsPartR  = 1.2 * 2.4
	almaOrbitsPartRD = 1.6 * 2.4
	almaOrbitsRMin   = 0.3
	almaOrbitsDots   = almaOrbitsCount * (almaOrbitsGhosts + almaOrbitsParts)
)

var almaOrbitsRS = math.Pow(almaOrbitsN/300, 0.6)

type almaOrbDot struct {
	x, y, z, r, white, a float64
}

// almaOrbOrbitsDraw is Alma's w5OrbitsDraw: 3 tilted orbital rings with 10
// ghost dots and 3 orbiting particles each.
func almaOrbOrbitsDraw(pt *ui.Painter, r ui.Rect, dark bool, disableAnim bool) {
	sv := almaOrbTime(pt, almaOrbitsSpeed, disableAnim)
	scale := float64(r.W) / almaOrbitsN
	const half = almaOrbitsN / 2
	const rad = half * 0.82
	sinO, cosO := math.Sin(sv*0.12), math.Cos(sv*0.12)
	sinN, cosN := math.Sin(0.3), math.Cos(0.3)
	proj := func(v, b, x float64) (float64, float64, float64) {
		g := v*cosO + x*sinO
		u := -v*sinO + x*cosO
		h := b*cosN - u*sinN
		R := b*sinN + u*cosN
		return half + g, half - h, R
	}
	var dots [almaOrbitsDots]almaOrbDot
	n := 0
	for h := 0; h < almaOrbitsCount; h++ {
		hf := float64(h)
		R, k, D := almaOrbHash(hf, 1.7), almaOrbHash(hf, 5.2), almaOrbHash(hf, 8.9)
		i := rad * (0.45 + 0.52*R)
		d := R * 2 * math.Pi
		y := math.Acos(2*k - 1)
		p, f, P := math.Sin(y)*math.Cos(d), math.Cos(y), math.Sin(y)*math.Sin(d)
		m, w, M := -f, p, 0.0
		S := math.Max(1e-6, math.Sqrt(m*m+w*w))
		m, w = m/S, w/S
		N, E, I := f*M-P*w, P*m-p*M, p*w-f*m
		O := 0.25 + 0.55*D
		if D <= 0.5 {
			O = -O
		}
		at := func(L float64) (float64, float64, float64) {
			return proj(
				(m*math.Cos(L)+N*math.Sin(L))*i,
				(w*math.Cos(L)+E*math.Sin(L))*i,
				(M*math.Cos(L)+I*math.Sin(L))*i,
			)
		}
		for A := 0; A < almaOrbitsGhosts; A++ {
			x, yy, z := at(float64(A) / almaOrbitsGhosts * 2 * math.Pi)
			T := (z/i + 1) / 2
			dots[n] = almaOrbDot{x, yy, z, almaOrbitsGhostR * almaOrbitsRS, 0.72, almaOrbitsGhostA * (0.4 + 0.6*T)}
			n++
		}
		for A := 0; A < almaOrbitsParts; A++ {
			x, yy, z := at(sv*O + float64(A)/almaOrbitsParts*2*math.Pi + k*6)
			T := (z/i + 1) / 2
			dots[n] = almaOrbDot{x, yy, z, (almaOrbitsPartR + almaOrbitsPartRD*T) * almaOrbitsRS, 0.3 - 0.22*T, 1}
			n++
		}
	}
	for i := 1; i < n; i++ {
		for j := i; j > 0 && dots[j].z < dots[j-1].z; j-- {
			dots[j], dots[j-1] = dots[j-1], dots[j]
		}
	}
	for i := 0; i < n; i++ {
		dt := &dots[i]
		if dt.a < 0.02 {
			continue
		}
		wv := math.Min(1, math.Max(0, dt.white))
		if dark {
			wv = 1 - wv
		}
		g := uint8(math.Round(wv * 255))
		rr := math.Max(almaOrbitsRMin, dt.r) * scale
		cx, cy := float64(r.X)+dt.x*scale, float64(r.Y)+dt.y*scale
		almaFillCircle(pt, float32(cx), float32(cy), float32(rr), s.RGBA(g, g, g, float32(dt.a)))
	}
}

// ---- Shared helpers for y2 orbs (y2_orb.go) ----

const almaY2OrbN = 20.0

var almaY2OrbRS = math.Pow(almaY2OrbN/300, 0.6)

func almaOrbNoise(o, n float64) float64 {
	sv, a := math.Floor(o), math.Floor(n)
	t, e := o-sv, n-a
	t, e = t*t*(3-2*t), e*e*(3-2*e)
	c, r, l, v := almaOrbHash(sv, a), almaOrbHash(sv+1, a), almaOrbHash(sv, a+1), almaOrbHash(sv+1, a+1)
	return c + (r-c)*t + (l-c)*e + (c-r-l+v)*t*e
}

func almaOrbFib(i, n int) (x, y, z float64) {
	g := math.Pi * (3 - math.Sqrt(5))
	y = 1 - 2*(float64(i)+0.5)/float64(n)
	r := math.Sqrt(1 - y*y)
	e := float64(i) * g
	return r * math.Cos(e), y, r * math.Sin(e)
}

func almaOrbAngDiff(o, n float64) float64 {
	return math.Atan2(math.Sin(o-n), math.Cos(o-n))
}

type almaOrbProj struct {
	sy, cy, sp, cp, ox, oy, k float64
}

func almaOrbMakeProj(yaw, pitch, ox, oy, k float64) almaOrbProj {
	return almaOrbProj{math.Sin(yaw), math.Cos(yaw), math.Sin(pitch), math.Cos(pitch), ox, oy, k}
}

func (q *almaOrbProj) at(v, b, x float64) (px, py, pz float64) {
	g := v*q.cy + x*q.sy
	u := -v*q.sy + x*q.cy
	h := b*q.cp - u*q.sp
	return q.ox + g*q.k, q.oy - h*q.k, b*q.sp + u*q.cp
}

func almaOrbFillDots(pt *ui.Painter, box ui.Rect, dots []almaOrbDot, dark bool, rMin float64) {
	for i := 1; i < len(dots); i++ {
		for j := i; j > 0 && dots[j].z < dots[j-1].z; j-- {
			dots[j], dots[j-1] = dots[j-1], dots[j]
		}
	}
	scale := float64(box.W) / almaY2OrbN
	for i := range dots {
		d := &dots[i]
		if d.a < 0.02 {
			continue
		}
		w := math.Min(1, math.Max(0, d.white))
		if dark {
			w = 1 - w
		}
		g := uint8(math.Round(w * 255))
		rad := math.Max(rMin, d.r) * scale
		cx, cy := float64(box.X)+d.x*scale, float64(box.Y)+d.y*scale
		almaFillCircle(pt, float32(cx), float32(cy), float32(rad), s.RGBA(g, g, g, float32(math.Min(1, d.a))))
	}
}

// ---- 3. Searching: Scanning Meridian Globe (y2_orb.go) ----

const (
	almaGlobeSpeed   = 2.665
	almaGlobeRings   = 6
	almaGlobeLon     = 14
	almaGlobeRBase   = 1.05
	almaGlobeRDepth  = 2.975
	almaGlobeRBoost  = 1.0
	almaGlobeInkFar  = 0.62
	almaGlobeInkSpan = 0.54
	almaGlobeScanMul = 4.335
	almaGlobeDim     = 0.45
	almaGlobeRMin    = 0.3
	almaGlobeDots    = 54 // 1 + 7 + 12 + 14 + 12 + 7 + 1
)

func almaOrbGlobeDraw(pt *ui.Painter, box ui.Rect, dark bool, disableAnim bool) {
	sv := almaOrbTime(pt, almaGlobeSpeed, disableAnim)
	const half = almaY2OrbN / 2
	proj := almaOrbMakeProj(sv*0.5, 0.4+0.06*math.Sin(sv*0.35), half, half, half*0.82)
	scan := sv * (0.5 + (1.7-0.5)*almaGlobeScanMul)
	var dots [almaGlobeDots]almaOrbDot
	n := 0
	for k := 0; k <= almaGlobeRings; k++ {
		ang := -math.Pi/2 + float64(k)/almaGlobeRings*math.Pi
		d, y := math.Cos(ang), math.Sin(ang)
		cnt := max(1, int(math.Round(math.Abs(d)*almaGlobeLon)))
		for f := 0; f < cnt && n < almaGlobeDots; f++ {
			P := float64(f) / float64(cnt) * 2 * math.Pi
			m, w, M := proj.at(d*math.Cos(P), y, d*math.Sin(P))
			S := (M + 1) / 2
			N := almaOrbAngDiff(P+sv*0.5, scan)
			E := math.Exp(-(N*N)/0.18) * math.Max(0, M)
			dots[n] = almaOrbDot{
				x:     m,
				y:     w,
				z:     M,
				r:     (almaGlobeRBase + almaGlobeRDepth*S + almaGlobeRBoost*E) * almaY2OrbRS,
				white: almaGlobeInkFar - almaGlobeInkSpan*S,
				a:     almaGlobeDim + (1-almaGlobeDim)*math.Min(1, E),
			}
			n++
		}
	}
	almaOrbFillDots(pt, box, dots[:n], dark, almaGlobeRMin)
}

// ---- 4. Skills / Shaping: Circle -> Triangle -> Square Morph (y2_orb.go) ----

const (
	almaMorphSpeed  = 2.08
	almaMorphRDot   = 0.021231
	almaMorphDots   = 18
	almaMorphSpread = 1.45
	almaMorphRMin   = 0.25
	almaMorphSamp   = 160
	almaMorphHold   = 1.4
	almaMorphMove   = 0.9
)

var (
	almaMorphTri = [...][2]float64{{0, -0.26}, {0.24, 0.16}, {-0.24, 0.16}}
	almaMorphSq  = [...][2]float64{{0, -0.2}, {0.2, -0.2}, {0.2, 0.2}, {-0.2, 0.2}, {-0.2, -0.2}}
)

func almaMorphPoly(o [][2]float64, t float64) (float64, float64) {
	n := len(o)
	var seg [5]float64
	total := 0.0
	for i := 0; i < n; i++ {
		e, c := o[i], o[(i+1)%n]
		seg[i] = math.Hypot(c[0]-e[0], c[1]-e[1])
		total += seg[i]
	}
	e, c := t*total, 0
	for e > seg[c] && c < n-1 {
		e -= seg[c]
		c++
	}
	r, l := o[c], o[(c+1)%n]
	v := 0.0
	if seg[c] != 0 {
		v = math.Min(1, e/seg[c])
	}
	return r[0] + (l[0]-r[0])*v, r[1] + (l[1]-r[1])*v
}

func almaMorphShape(i int, t float64) (float64, float64) {
	switch i {
	case 0:
		a := -math.Pi/2 + t*2*math.Pi
		return math.Cos(a) * 0.24, math.Sin(a) * 0.24
	case 1:
		return almaMorphPoly(almaMorphTri[:], t)
	default:
		return almaMorphPoly(almaMorphSq[:], t)
	}
}

func almaOrbMorphDraw(pt *ui.Painter, box ui.Rect, dark bool, disableAnim bool) {
	sv := almaOrbTime(pt, almaMorphSpeed, disableAnim)
	const span = almaMorphHold + almaMorphMove
	c := math.Mod(sv, span*3)
	r := int(math.Floor(c / span))
	l := c - float64(r)*span
	v := 0.0
	if l > almaMorphHold {
		x := (l - almaMorphHold) / almaMorphMove
		v = x * x * (3 - 2*x)
	}
	var h [almaMorphSamp][2]float64
	for m := range h {
		w := float64(m) / almaMorphSamp
		ax, ay := almaMorphShape(r, w)
		bx, by := almaMorphShape((r+1)%3, w)
		h[m] = [2]float64{(ax + (bx-ax)*v) * almaMorphSpread, (ay + (by-ay)*v) * almaMorphSpread}
	}
	var R [almaMorphSamp]float64
	k := 0.0
	for m := range h {
		w, M := h[m], h[(m+1)%almaMorphSamp]
		R[m] = math.Hypot(M[0]-w[0], M[1]-w[1])
		k += R[m]
	}
	rad := math.Max(0.35, almaMorphRDot*1.35*almaMorphSpread*almaY2OrbN)
	d := 1 + 0.02*math.Sin(l*3.1)
	const p = almaY2OrbN / 2
	var dots [almaMorphDots]almaOrbDot
	f, P := 0, 0.0
	for m := range dots {
		w := float64(m) / almaMorphDots * k
		for P+R[f] < w && f < almaMorphSamp-1 {
			P += R[f]
			f++
		}
		M, S := h[f], h[(f+1)%almaMorphSamp]
		N := 0.0
		if R[f] != 0 {
			N = math.Min(1, (w-P)/R[f])
		}
		E, I := (M[0]+(S[0]-M[0])*N)*d, (M[1]+(S[1]-M[1])*N)*d
		dots[m] = almaOrbDot{x: p + E*almaY2OrbN, y: p + I*almaY2OrbN, r: rad, white: 0.1, a: 1}
	}
	almaOrbFillDots(pt, box, dots[:], dark, almaMorphRMin)
}

// ---- 5. Tools / Connecting: Constellation Web (y2_orb.go) ----

const (
	almaWebSpeed   = 6.63
	almaWebNodes   = 8
	almaWebThr     = 0.72
	almaWebSignals = 1
	almaWebNodeR   = 2.128
	almaWebNodeRD  = 2.736
	almaWebLineW   = 0.8
	almaWebRMin    = 0.3
)

func almaOrbWebDraw(pt *ui.Painter, box ui.Rect, dark bool, disableAnim bool) {
	sv := almaOrbTime(pt, almaWebSpeed, disableAnim)
	const half = almaY2OrbN / 2
	proj := almaOrbMakeProj(sv*0.12, 0.32, half, half, half*0.8)
	var h [almaWebNodes][3]float64
	for i := range h {
		fi := float64(i)
		x, y, z := almaOrbFib(i, almaWebNodes)
		x += 0.3 * (almaOrbNoise(fi*0.31+9, sv*0.24) - 0.5) * 2
		y += 0.3 * (almaOrbNoise(fi*0.53+27, sv*0.21) - 0.5) * 2
		z += 0.3 * (almaOrbNoise(fi*0.77+55, sv*0.27) - 0.5) * 2
		l := math.Sqrt(x*x + y*y + z*z)
		h[i] = [3]float64{x / l, y / l, z / l}
	}
	scale := float64(box.W) / almaY2OrbN
	lw := float32(math.Max(0.6, almaWebLineW*almaY2OrbRS) * scale)
	var seg [2][2]float32
	for i := 0; i < almaWebNodes; i++ {
		for j := i + 1; j < almaWebNodes; j++ {
			dx, dy, dz := h[i][0]-h[j][0], h[i][1]-h[j][1], h[i][2]-h[j][2]
			P := math.Sqrt(dx*dx + dy*dy + dz*dz)
			if P >= almaWebThr {
				continue
			}
			m, w, M := proj.at(h[i][0], h[i][1], h[i][2])
			S, N, E := proj.at(h[j][0], h[j][1], h[j][2])
			I := ((M+E)/2 + 1) / 2
			a := (1 - P/almaWebThr) * (0.3 + 0.55*I)
			if a < 0.02 {
				continue
			}
			g := uint8(math.Round(0.42 * 255))
			if dark {
				g = uint8(math.Round(0.58 * 255))
			}
			seg[0] = [2]float32{box.X + float32(m*scale), box.Y + float32(w*scale)}
			seg[1] = [2]float32{box.X + float32(S*scale), box.Y + float32(N*scale)}
			pt.StrokePolyline(seg[:], lw, s.RGBA(g, g, g, float32(a)))
		}
	}
	var dots [almaWebNodes + almaWebSignals]almaOrbDot
	n := 0
	for i := range h {
		d, y, p := proj.at(h[i][0], h[i][1], h[i][2])
		f := (p + 1) / 2
		P := 1 + 0.25*math.Sin(sv*1.4+float64(i)*2.7)
		dots[n] = almaOrbDot{x: d, y: y, z: p, r: (almaWebNodeR + almaWebNodeRD*f) * P * almaY2OrbRS, white: 0.55 - 0.45*f, a: 1}
		n++
	}
	for i := 0; i < almaWebSignals; i++ {
		fi := float64(i)
		d := math.Floor(sv*0.55 + fi*7.31)
		y := int(math.Floor(almaOrbHash(d, fi*3.1+1.7) * almaWebNodes))
		p := int(math.Floor(almaOrbHash(d, fi*5.7+4.2) * almaWebNodes))
		if y == p {
			continue
		}
		f := sv*0.55 + fi*7.31
		f -= math.Floor(f)
		X := h[y][0] + (h[p][0]-h[y][0])*f
		Y := h[y][1] + (h[p][1]-h[y][1])*f
		Z := h[y][2] + (h[p][2]-h[y][2])*f
		M := math.Max(1e-6, math.Sqrt(X*X+Y*Y+Z*Z))
		S, N, E := proj.at(X/M, Y/M, Z/M)
		I := (E + 1) / 2
		dots[n] = almaOrbDot{x: S, y: N, z: E, r: (almaWebNodeR*1.5 + almaWebNodeRD*I) * almaY2OrbRS, white: 0.05, a: 0.5 + 0.5*I}
		n++
	}
	almaOrbFillDots(pt, box, dots[:n], dark, almaWebRMin)
}

// ---- 6. Compacting / Weaving: Three-Strand Braid (y2_orb.go) ----

const (
	almaBraidSpeed  = 2.75
	almaBraidStrand = 6
	almaBraidTurns  = 3
	almaBraidGhosts = 17
	almaBraidRBase  = 1.632
	almaBraidRDepth = 2.448
	almaBraidRMin   = 0.3
)

func almaOrbBraidDraw(pt *ui.Painter, box ui.Rect, dark bool, disableAnim bool) {
	sv := almaOrbTime(pt, almaBraidSpeed, disableAnim)
	const half = almaY2OrbN / 2
	const r = half * 0.76
	proj := almaOrbMakeProj(sv*0.4, 0.3, half, half, 1)
	var dots [almaBraidGhosts + 3*almaBraidStrand]almaOrbDot
	n := 0
	for i := 0; i < almaBraidGhosts; i++ {
		x, y, z := almaOrbFib(i, almaBraidGhosts)
		k, D, Z := proj.at(x*r, y*r, z*r)
		d := (Z/r + 1) / 2
		dots[n] = almaOrbDot{x: k, y: D, z: Z, r: 0.8 * almaY2OrbRS, white: 0.78, a: 0.1 + 0.22*d}
		n++
	}
	for h := 0; h < 3; h++ {
		R := float64(h) / 3 * 2 * math.Pi
		for k := 0; k < almaBraidStrand; k++ {
			fr := float64(k)/almaBraidStrand + sv*0.045
			D := ((fr-math.Floor(fr))*2 - 1) * 0.96
			i := math.Sqrt(math.Max(0, 1-D*D))
			d := math.Min(1, (1-math.Abs(D))/0.1)
			y := D*math.Pi*almaBraidTurns + R
			p := 1 + 0.075*math.Sin(D*math.Pi*almaBraidTurns*2+R*2+sv*0.8)
			f := i * r * p
			P, m, w := proj.at(math.Cos(y)*f, D*r*p, math.Sin(y)*f)
			M := (w/r + 1) / 2
			dots[n] = almaOrbDot{
				x:     P,
				y:     m,
				z:     w,
				r:     (almaBraidRBase + almaBraidRDepth*M) * almaY2OrbRS,
				white: 0.55 - 0.45*M,
				a:     d * (0.45 + 0.55*M),
			}
			n++
		}
	}
	almaOrbFillDots(pt, box, dots[:n], dark, almaBraidRMin)
}
