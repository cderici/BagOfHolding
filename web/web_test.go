package web

import (
	"bytes"
	"html/template"
	"image/png"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

func read(t *testing.T, name string) string {
	t.Helper()
	b, err := fs.ReadFile(Files, name)
	if err != nil {
		t.Fatalf("%s: %v (run \"make web\" to build the bundle)", name, err)
	}
	return string(b)
}

// TestPageFitsTheCSP checks that the page needs nothing the
// Content-Security-Policy forbids: no inline scripts, inline styles or
// inline event handlers, and only same-origin resources.
func TestPageFitsTheCSP(t *testing.T) {
	html := read(t, "index.html")
	for _, m := range regexp.MustCompile(`(?s)<script\b([^>]*)>(.*?)</script>`).FindAllStringSubmatch(html, -1) {
		if !strings.Contains(m[1], `src="/`) || strings.TrimSpace(m[2]) != "" {
			t.Errorf("inline or foreign script: %q", m[0])
		}
	}
	for _, bad := range []string{"<style", " style=", "javascript:", "http://", "https://"} {
		if strings.Contains(html, bad) {
			t.Errorf("index.html contains %q", bad)
		}
	}
	if m := regexp.MustCompile(`\son[a-z]+\s*=`).FindString(html); m != "" {
		t.Errorf("index.html has an inline event handler: %q", m)
	}
	if !strings.Contains(html, `<script type="module" src="/app.js"></script>`) ||
		!strings.Contains(html, `<link rel="stylesheet" href="/style.css">`) {
		t.Error("index.html does not load /app.js and /style.css")
	}
}

// TestPageTemplate checks that index.html is a template that the server
// can fill in with the title.
func TestPageTemplate(t *testing.T) {
	tpl, err := template.New("index.html").Parse(read(t, "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if err := tpl.Execute(&b, struct{ Title string }{"Ada & Bora's <Depot>"}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"<title>Ada &amp; Bora&#39;s &lt;Depot&gt;</title>",
		`<meta name="application-name" content="Ada &amp; Bora&#39;s &lt;Depot&gt;">`,
	} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("the page lacks %q", want)
		}
	}
}

// TestPageHasTheScriptsElements checks that every element the script
// looks up by id exists in index.html.
func TestPageHasTheScriptsElements(t *testing.T) {
	html := read(t, "index.html")
	srcs, err := filepath.Glob("src/*.ts")
	if err != nil || len(srcs) == 0 {
		t.Fatalf("sources %v %v", srcs, err)
	}
	n := 0
	for _, f := range srcs {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range regexp.MustCompile(`byId\("([a-z0-9-]+)"\)`).FindAllStringSubmatch(string(b), -1) {
			n++
			if !strings.Contains(html, `id="`+m[1]+`"`) {
				t.Errorf("%s looks up #%s, which index.html lacks", f, m[1])
			}
		}
	}
	if n < 10 {
		t.Errorf("only %d lookups found", n)
	}
}

// TestBundleIsBuilt checks that the embedded bundle exists and is the
// page script, so a binary never ships without it.
func TestBundleIsBuilt(t *testing.T) {
	js := read(t, "dist/app.js")
	for _, want := range []string{"/api/items", "/auth/webauthn/login/begin", "/api/next-number"} {
		if !strings.Contains(js, want) {
			t.Errorf("dist/app.js lacks %q", want)
		}
	}
	if strings.Contains(js, "eval(") || strings.Contains(js, "new Function(") {
		t.Error("dist/app.js uses eval, which the CSP forbids")
	}
}

// TestNoHTMLFromText checks that the page script never parses text as
// HTML, so household text can't become markup.
func TestNoHTMLFromText(t *testing.T) {
	srcs, _ := filepath.Glob("src/*.ts")
	for _, f := range srcs {
		if strings.HasSuffix(f, ".test.ts") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, bad := range []string{"innerHTML", "outerHTML", "insertAdjacentHTML", "document.write", "DOMParser"} {
			if strings.Contains(string(b), bad) {
				t.Errorf("%s uses %s", f, bad)
			}
		}
	}
}

// TestFontsCarryTheirLicenses checks that every embedded font family ships
// with its SIL Open Font License text.
func TestFontsCarryTheirLicenses(t *testing.T) {
	fonts, err := fs.Glob(Files, "fonts/*.woff2")
	if err != nil || len(fonts) != 6 {
		t.Fatalf("fonts %q %v", fonts, err)
	}
	license := map[string]string{"inter": "OFL-Inter.txt", "geist": "OFL-Geist.txt", "jetbrains": "OFL-JetBrainsMono.txt"}
	for _, f := range fonts {
		family := strings.SplitN(strings.TrimPrefix(f, "fonts/"), "-", 2)[0]
		name, ok := license[family]
		if !ok {
			t.Errorf("%s: no license known for family %q", f, family)
			continue
		}
		if text := read(t, "fonts/"+name); !strings.Contains(text, "SIL Open Font License, Version 1.1") {
			t.Errorf("%s does not hold the OFL text", name)
		}
	}
	css := read(t, "style.css")
	for _, f := range fonts {
		if !strings.Contains(css, `url("/`+f+`")`) {
			t.Errorf("style.css doesn't use %s", f)
		}
	}
}

// TestIcons checks the icons' sizes, and that the maskable icon draws
// nothing outside the circle of 40 % radius that Android's masks keep.
func TestIcons(t *testing.T) {
	for name, size := range map[string]int{"icon-192.png": 192, "icon-512.png": 512, "icon-maskable-512.png": 512} {
		img, err := png.Decode(strings.NewReader(read(t, "icons/"+name)))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if b := img.Bounds(); b.Dx() != size || b.Dy() != size {
			t.Errorf("%s is %v", name, b)
		}
		if name != "icon-maskable-512.png" {
			continue
		}
		outside := 0
		for y := range size {
			for x := range size {
				dx, dy := float64(x)+0.5-256, float64(y)+0.5-256
				if dx*dx+dy*dy <= 0.4*512*0.4*512 {
					continue
				}
				r, g, b, a := img.At(x, y).RGBA()
				if r>>8 != 0x0d || g>>8 != 0x14 || b>>8 != 0x22 || a>>8 != 0xff {
					outside++
				}
			}
		}
		if outside > 0 {
			t.Errorf("%s: %d pixels outside the safe circle are not the background", name, outside)
		}
	}
}

// TestTouchTargets checks DESIGN's rule that every control is at least
// 44 px to tap. A button rule that makes a button smaller (min-height,
// height or width below 44px) needs a ::after rule on the same selector,
// positioned absolutely, whose negative inset brings the tap area to
// 44 px.
func TestTouchTargets(t *testing.T) {
	css := regexp.MustCompile(`(?s)/\*.*?\*/`).ReplaceAllString(read(t, "style.css"), "")
	rules := map[string]string{}
	for _, m := range regexp.MustCompile(`([^{}]+)\{([^{}]*)\}`).FindAllStringSubmatch(css, -1) {
		for _, sel := range strings.Split(m[1], ",") {
			rules[strings.TrimSpace(sel)] += ";" + m[2]
		}
	}
	px := func(decls, prop string) (int, bool) {
		m := regexp.MustCompile(`;\s*` + prop + `:\s*(-?\d+)px`).FindStringSubmatch(decls)
		if m == nil {
			return 0, false
		}
		n, _ := strconv.Atoi(m[1])
		return n, true
	}
	small := 0
	for sel, decls := range rules {
		// Only rules whose last part is the button itself ("button.icon",
		// ".suggest button"), not something inside a button.
		if last := sel[strings.LastIndexAny(sel, " >")+1:]; !strings.HasPrefix(last, "button") || strings.Contains(last, "::") {
			continue
		}
		size := 44
		for _, prop := range []string{"min-height", "height", "width"} {
			if n, ok := px(decls, prop); ok && n < size {
				size = n
			}
		}
		if size >= 44 {
			continue
		}
		small++
		after := rules[sel+"::after"]
		inset, ok := px(after, "inset")
		if !ok || !strings.Contains(after, "position: absolute") || !strings.Contains(after, `content: ""`) || size-2*inset < 44 {
			t.Errorf("%s is %d px; it needs %s::after with position: absolute and an inset of at most -%dpx", sel, size, sel, (44-size+1)/2)
		}
	}
	if small == 0 {
		t.Error("found no small button; the test reads style.css wrongly")
	}
}
