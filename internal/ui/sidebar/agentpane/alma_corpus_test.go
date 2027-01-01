// Surface: Native typesetting and long document boundaries in Agent replies.
// Adapted from Alma desktop-native/internal/app. Copyright (c) 2025-2026 yetone.
// MIT, see THIRD_PARTY_LICENSES.md.
package agentpane

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
)

// mathCorpus is common LaTeX as models and papers write it; every entry
// must parse, or the whole formula falls back to its TeX source
// (Discord: WSFcloud, a \notin in a sum's limit).
var mathCorpus = []string{
	// the report
	`= \frac{1}{f} \sum_{g\notin\Phi} \sum_{\chi\in\hat G} \chi(g) w(g)`,
	`\sum_{g\not\in\Phi} \overline{\chi(g)}`,
	// Greek
	`\alpha\beta\gamma\delta\epsilon\varepsilon\zeta\eta\theta\vartheta\iota\kappa\lambda\mu\nu\xi\pi\varpi\rho\varrho\sigma\varsigma\tau\upsilon\phi\varphi\chi\psi\omega`,
	`\Gamma\Delta\Theta\Lambda\Xi\Pi\Sigma\Upsilon\Phi\Psi\Omega`,
	`\varGamma\varDelta\varTheta\varLambda\varXi\varPi\varSigma\varUpsilon\varPhi\varPsi\varOmega`,
	`\digamma\varkappa`,
	// accents, braced and not
	`\hat G \hat{G} \hat{x} \bar x \bar{x} \tilde a \tilde{a} \vec v \vec{v} \dot x \ddot{x} \check c \breve b \acute a \grave a \mathring A`,
	`\widehat{ABC} \widetilde{xyz} \overline{AB} \underline{x} \overrightarrow{AB} \overleftarrow{AB}`,
	`\hat\chi \bar\Phi \tilde\psi`,
	// relations and negations
	`a \notin B, a \not\in B, a \ni b, a \not= b, a \neq b, a \ne b, A \nsubseteq B, A \subsetneq B, a \nleq b, a \ngeq b`,
	`\leq \geq \le \ge \ll \gg \approx \sim \simeq \cong \equiv \propto \perp \parallel \mid \nmid \subset \supset \subseteq \supseteq \in \ni`,
	`\to \mapsto \rightarrow \leftarrow \Rightarrow \Leftarrow \Leftrightarrow \iff \implies \longrightarrow \hookrightarrow \uparrow`,
	// big operators
	`\sum_{i=1}^{n} i^2 = \frac{n(n+1)(2n+1)}{6}`,
	`\prod_{p \text{ prime}} \frac{1}{1-p^{-s}} = \sum_{n\ge1} n^{-s}`,
	`\int_0^\infty e^{-x^2}\,dx = \frac{\sqrt\pi}{2}`,
	`\iint_D f \, dA, \oint_C F\cdot dr, \iiint_V`,
	`\bigcup_{i\in I} A_i \bigcap_{j} B_j \bigoplus_k V_k \bigotimes \coprod \bigvee \bigwedge`,
	`\lim_{n\to\infty} \left(1+\frac1n\right)^n = e`,
	`\sum_{\substack{0<i<m\\0<j<n}} P(i,j)`,
	`\sum\limits_{k} a_k \quad \int\nolimits_a^b`,
	// fractions, roots
	`\frac{a}{b} \dfrac{a}{b} \tfrac12 \frac 1 2 \cfrac{1}{1+\cfrac{1}{x}}`,
	`\sqrt{2} \sqrt[3]{x} \binom{n}{k} \tbinom nk {n \choose k}`,
	// delimiters
	`\left( \frac{a}{b} \right) \left[ x \right] \left\{ y \right\} \left| z \right| \left\| v \right\| \left\langle u, v \right\rangle \left. f \right|_0^1`,
	`\left\lfloor x \right\rfloor \left\lceil y \right\rceil \bigl( \bigr) \Bigl[ \Bigr] \biggl\{ \biggr\}`,
	`\left( a \middle| b \right)`,
	`|x| \|v\| \lvert x \rvert \lVert v \rVert`,
	// fonts
	`\mathbb{R}^n \mathbb{Z} \mathbb N \mathcal{O}(n) \mathfrak{g} \mathscr{L} \mathbf{x} \boldsymbol{\mu} \mathrm{d}x \mathsf{T} \mathtt{f} \mathit{ab}`,
	`\R \N \Z \Q \C`,
	`\operatorname{tr}(A) \operatorname{rank} M \operatorname*{arg\,max}_x f(x)`,
	`\sin x \cos x \tan\theta \log_2 n \ln x \exp(x) \det A \dim V \ker f \max_i \min_j \sup \inf \gcd(a,b) \Pr[X]`,
	`\text{if } x > 0 \textbf{bold} \textit{it} \mathrm{const}`,
	// environments
	"\\begin{aligned} a &= b + c \\\\ &= d \\end{aligned}",
	"\\begin{align} x &= 1 \\\\ y &= 2 \\end{align}",
	"\\begin{cases} 1 & x > 0 \\\\ 0 & \\text{otherwise} \\end{cases}",
	"\\begin{pmatrix} a & b \\\\ c & d \\end{pmatrix} \\begin{bmatrix} 1 & 0 \\\\ 0 & 1 \\end{bmatrix} \\begin{vmatrix} a & b \\\\ c & d \\end{vmatrix}",
	"\\begin{array}{c|c} a & b \\\\ \\hline c & d \\end{array}",
	"\\begin{gathered} a \\\\ b \\end{gathered}",
	"\\begin{split} f(x) &= x^2 \\\\ &= x \\cdot x \\end{split}",
	"\\begin{equation} E = mc^2 \\end{equation}",
	"\\begin{matrix} 1 & 2 \\\\ 3 & 4 \\end{matrix}",
	// misc
	`\infty \partial \nabla \forall \exists \nexists \emptyset \varnothing \neg \wedge \vee \cap \cup \setminus \times \div \pm \mp \cdot \circ \bullet \star \ast \oplus \otimes \dagger \ell \hbar \Re \Im \aleph \wp \angle \triangle \square \top \bot \vdash \models`,
	`\ldots \cdots \vdots \ddots \dots`,
	`x' f''(x) a^{b^c} x_{i_j} {}^{14}C`,
	`\overbrace{a+b}^{n} \underbrace{c+d}_{m}`,
	`\stackrel{?}{=} \overset{def}{=} \underset{x}{\arg\min}`,
	`\boxed{x=1}`,
	`\phantom{x} \hspace{1em} \quad \qquad \, \; \! \:`,
	`\color{red}{x} \textcolor{blue}{y}`,
	`a \bmod b, a \pmod{n}, a \mod n`,
	`\xrightarrow{f} \xleftarrow[g]{}`,
	`\tag{1} x`,
	`\nonumber x`,
	`\big( \Big( \bigg( \Bigg(`,
	`\langle x \rangle \lceil x \rceil \lfloor x \rfloor`,
	`\{ x \mid x > 0 \}`,
	`\% \$ \& \# \_ \{ \}`,
	`\lVert x \rVert_2^2`,
	`\mathbb{E}[X] = \sum_x x\,P(X=x)`,
	`\frac{\partial^2 u}{\partial t^2} = c^2 \nabla^2 u`,
	`\hat{\beta} = (X^\top X)^{-1} X^\top y`,
	`f: \mathbb{R} \to \mathbb{R}, \; x \mapsto x^2`,
	`\int\!\!\int`,
	`\displaystyle\sum_{n=1}^\infty \frac{1}{n^2} = \frac{\pi^2}{6}`,
	`\vec{a} \cdot \vec{b} = |\vec a||\vec b|\cos\theta`,
	`\varepsilon > 0 \;\exists\, \delta > 0`,
	`\sum_{\chi \bmod q} \chi(n)\overline{\chi}(m)`,
	`\frac{1}{|G|}\sum_{g\in G}\chi(g)\overline{\psi(g)}`,
	`\cancel{x} \bcancel{y} \xcancel{z} \sout{w}`,
	`\overleftrightarrow{AB} \underrightarrow{x} \underleftarrow{x} \widecheck{x} \underbar{x}`,
	`\imath \jmath \Alpha \Beta \Bbbk \enspace \strut \mathstrut \slash`,
	`a \coloneqq b \eqqcolon c`,
	`\hspace{1em} \kern3mu \mkern-2mu \hskip 2pt \mspace{6mu}`,
	`{a \over b} {a \atop b} {n \brack k} {n \brace k}`,
	`\xRightarrow{x} \xLeftarrow{y} \xleftrightarrow{z} \xmapsto{w} \xlongequal{=} \xhookrightarrow{h}`,
	`\smash[b]{y} \hphantom{x} \vphantom{X} \mathllap{/} \mathrlap{x}`,
	`\mathfrak{A} \mathfrak{so}(3) \frak g`,
}

func TestAgentAlmaDocuments(t *testing.T) {
	t.Run("user reads the same math inline and on its own line", func(t *testing.T) {
		// Given Alma's corpus of fractions, integrals, arrays and other common expressions.
		for _, tex := range mathCorpus {
			// When the conversation measures inline and display math.
			for _, display := range []bool{false, true} {
				b, ok := mathLayout(tex, 15, display)
				// Then each expression occupies a finite visible box and can be painted.
				// A row of spacing commands has width but deliberately no ink.
				if !ok || !(b.w > 0 && b.w < 10000 && (b.h+b.d > 0 || strings.HasPrefix(tex, `\hspace`))) {
					t.Errorf("could not lay out %s", tex)
					continue
				}
				tt := ui.NewTester(func() {
					if display {
						msgMathBlock(ui.Current(), tex, 15, replyOptions{}.palette().TextPrimary, replyOptions{}.palette().TextMuted, "monospace")
					} else {
						renderResponseBody(newReplyUIState(), "inline", ui.NewSignal("Note \\("+tex+"\\)"), ui.NewSignal(true), nil, "", false, replyOptions{DisableAnim: true})
					}
				}, 480, 130)
				tt.Frame()
				tt.Close()
			}
		}
	})
	t.Run("user sees complete characters and lines at the preview limit", func(t *testing.T) {
		// Given short replies, multiline logs and a long line of Chinese text.
		// When the chat renders the first portion of each.
		// Then a line boundary is preferred and the final character stays intact.
		if s, cut := msgCapText("short"); cut || s != "short" {
			t.Fatalf("short text cut: %q %v", s, cut)
		}
		lines := strings.Repeat("a line of text\n", msgRenderCap/10)
		s, cut := msgCapText(lines)
		if !cut || len(s) > msgRenderCap || !strings.HasSuffix(s, "\n") || len(s) < msgRenderCap/2 {
			t.Fatalf("lines: cut=%v len=%d, want a whole line at most %d", cut, len(s), msgRenderCap)
		}
		// One line of multi-byte characters: cut on a character's boundary.
		wide := strings.Repeat("中", msgRenderCap)
		s, cut = msgCapText(wide)
		if !cut || !utf8.ValidString(s) || len(s) > msgRenderCap {
			t.Fatalf("wide: cut=%v len=%d valid=%v", cut, len(s), utf8.ValidString(s))
		}

	})
	t.Run("user reads source code across document pages without losing formatting", func(t *testing.T) {
		// Given paragraphs, code fences and a wide Unicode line.
		// When the document is opened in independently rendered pages.
		// Then each page has balanced fences and the text joins back without loss.
		const max = 64
		para := strings.Repeat("word ", 20) + "\n\n"
		code := "```go\n" + strings.Repeat("x := 1 // a line of code\n", 30) + "```\n\n"
		wide := strings.Repeat("中", 200) + "\n"
		s := para + para + code + para + wide + para + "~~~~\n" + strings.Repeat("y\n", 10) + "~~~~\n" + para + "```json\n{}\n" + strings.Repeat("{\"k\":1},", 100) + "\n{}\n```\n" + para
		blocks := msgFullBlocks(s, max)
		// Tool output is literal text. Splitting it must never add Markdown fences.
		if got := strings.Join(msgBlocks(s, max, false), ""); got != s {
			t.Fatal("tool output changed when expanded")
		}
		if len(blocks) < 5 {
			t.Fatalf("%d blocks", len(blocks))
		}
		for i, b := range blocks {
			if !utf8.ValidString(b) {
				t.Fatalf("block %d cut inside a character", i)
			}
			if len(b) > 4*max+len("```go\n")*2+64 {
				t.Fatalf("block %d is %d bytes", i, len(b))
			}
			// Each block's fences balance, so it renders alone as in the whole.
			open := ""
			for _, line := range strings.Split(b, "\n") {
				if f := msgFenceMark(strings.TrimLeft(line, " ")); f != "" {
					if open == "" {
						open = f
					} else if strings.HasPrefix(line, open) {
						open = ""
					}
				}
			}
			if open != "" {
				t.Fatalf("block %d leaves a fence open: %q", i, b)
			}
		}
		// Text with no fence long enough to be cut joins back to itself.
		plain := strings.Repeat(para, 40) + wide
		if got := strings.Join(msgFullBlocks(plain, max), ""); got != plain {
			t.Fatalf("plain text did not join back")
		}

	})
}
