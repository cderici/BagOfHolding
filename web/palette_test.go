package web

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// palettes are DESIGN.md's colour tables, plus the text colour on an
// accent button.
var palettes = map[string]map[string]string{
	"dark": {
		"--bg": "#0d1422", "--surface": "#151e30", "--surface-2": "#1b2539", "--line": "#2b3954",
		"--border": "#61739a", "--text": "#e8ecf3", "--muted": "#95a0b6", "--accent": "#ff7a33",
		"--accent-hover": "#ffa06b", "--glow": "#55cfe8", "--on-accent": "#0d1422",
	},
	"light": {
		"--bg": "#f4f6fa", "--surface": "#ffffff", "--surface-2": "#e9edf4", "--line": "#c9d1de",
		"--border": "#7d889d", "--text": "#121a2b", "--muted": "#4b5670", "--accent": "#b3460b",
		"--accent-hover": "#9a3b07", "--glow": "#0a6c86", "--on-accent": "#ffffff",
	},
}

var colourToken = regexp.MustCompile(`(--[a-z0-9-]+)\s*:\s*(#[0-9a-fA-F]{6})\s*;`)

// rawBlocks returns the text of style.css's top-level :root block (the
// dark palette) and of the :root block inside
// "@media (prefers-color-scheme: light)".
func rawBlocks(t *testing.T, css string) map[string]string {
	t.Helper()
	block := func(from int) string {
		start := strings.Index(css[from:], ":root {")
		if start < 0 {
			t.Fatal("no :root block")
		}
		start += from
		end := strings.Index(css[start:], "}")
		return css[start : start+end]
	}
	light := strings.Index(css, "@media (prefers-color-scheme: light)")
	if light < 0 {
		t.Fatal("no light palette")
	}
	return map[string]string{"dark": block(0), "light": block(light)}
}

// tokenBlocks returns the colour tokens of the two palette blocks.
func tokenBlocks(t *testing.T, css string) map[string]map[string]string {
	t.Helper()
	out := map[string]map[string]string{}
	for name, b := range rawBlocks(t, css) {
		m := map[string]string{}
		for _, x := range colourToken.FindAllStringSubmatch(b, -1) {
			m[x[1]] = strings.ToLower(x[2])
		}
		out[name] = m
	}
	return out
}

func luminance(hex string) float64 {
	v, _ := strconv.ParseUint(hex[1:], 16, 32)
	lin := func(c uint64) float64 {
		x := float64(c) / 255
		if x <= 0.04045 {
			return x / 12.92
		}
		return math.Pow((x+0.055)/1.055, 2.4)
	}
	return 0.2126*lin(v>>16&0xff) + 0.7152*lin(v>>8&0xff) + 0.0722*lin(v&0xff)
}

// contrast is the WCAG contrast ratio of two colours.
func contrast(a, b string) float64 {
	la, lb := luminance(a), luminance(b)
	return (max(la, lb) + 0.05) / (min(la, lb) + 0.05)
}

func TestContrastFormula(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want float64
	}{{"#000000", "#ffffff", 21}, {"#777777", "#ffffff", 4.48}, {"#ffffff", "#ffffff", 1}} {
		if got := contrast(c.a, c.b); math.Abs(got-c.want) > 0.01 {
			t.Errorf("contrast(%s, %s) = %.3f, want %.2f", c.a, c.b, got, c.want)
		}
	}
}

// TestPaletteContrast checks that style.css holds DESIGN.md's palettes and
// that they reach WCAG AA: every text colour 4.5:1 on every background
// and surface of its palette, input borders 3:1.
func TestPaletteContrast(t *testing.T) {
	blocks := tokenBlocks(t, read(t, "style.css"))
	for name, want := range palettes {
		got := blocks[name]
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("%s palette in style.css:\n%v\nwant\n%v", name, got, want)
			continue
		}
		grounds := []string{"--bg", "--surface", "--surface-2"}
		for _, text := range []string{"--text", "--muted", "--accent", "--accent-hover", "--glow"} {
			for _, g := range grounds {
				if r := contrast(want[text], want[g]); r < 4.5 {
					t.Errorf("%s: %s on %s is %.2f:1", name, text, g, r)
				}
			}
		}
		for _, g := range []string{"--accent", "--accent-hover"} {
			if r := contrast(want["--on-accent"], want[g]); r < 4.5 {
				t.Errorf("%s: --on-accent on %s is %.2f:1", name, g, r)
			}
		}
		for _, g := range grounds {
			if r := contrast(want["--border"], want[g]); r < 3 {
				t.Errorf("%s: --border on %s is %.2f:1", name, g, r)
			}
		}
	}
}

// textGrounds are the backgrounds that text may sit on.
var textGrounds = map[string]bool{
	"var(--bg)": true, "var(--surface)": true, "var(--surface-2)": true,
	"var(--accent)": true, "var(--accent-hover)": true, "transparent": true, "none": true,
}

// TestTextBackgrounds checks that every background behind text is an
// opaque palette token, so the contrast check covers it: in every rule
// whose selector has no "::" (pseudo-elements hold no text here), and on
// dialogs, whose browser default would be the system colour Canvas. Each
// palette sets its colour scheme.
func TestTextBackgrounds(t *testing.T) {
	css := regexp.MustCompile(`(?s)/\*.*?\*/`).ReplaceAllString(read(t, "style.css"), "")
	dialog := ""
	for _, m := range regexp.MustCompile(`([^{}]+)\{([^{}]*)\}`).FindAllStringSubmatch(css, -1) {
		sel := strings.TrimSpace(m[1])
		for _, decl := range strings.Split(m[2], ";") {
			prop, value, ok := strings.Cut(decl, ":")
			prop, value = strings.TrimSpace(prop), strings.TrimSpace(value)
			if !ok || (prop != "background" && prop != "background-color" && prop != "background-image") {
				continue
			}
			if sel == "dialog" {
				dialog = value
			}
			if !strings.Contains(sel, "::") && !textGrounds[value] {
				t.Errorf("%s { %s: %s } is not a palette background", sel, prop, value)
			}
		}
	}
	if !textGrounds[dialog] || dialog == "transparent" || dialog == "none" {
		t.Errorf("dialog background %q", dialog)
	}
	for name, block := range rawBlocks(t, read(t, "style.css")) {
		if !strings.Contains(block, "color-scheme: "+name+";") {
			t.Errorf("the %s palette doesn't set its color-scheme", name)
		}
	}
}

// TestTextColours checks that every text colour in style.css is a token
// whose contrast TestPaletteContrast checks, and that placeholders use one
// too: the browser's default placeholder grey is too faint on the dark
// surfaces.
func TestTextColours(t *testing.T) {
	css := regexp.MustCompile(`(?s)/\*.*?\*/`).ReplaceAllString(read(t, "style.css"), "")
	checked := map[string]bool{
		"var(--text)": true, "var(--muted)": true, "var(--accent)": true, "var(--accent-hover)": true,
		"var(--glow)": true, "var(--on-accent)": true,
	}
	placeholder := false
	for _, m := range regexp.MustCompile(`([^{}]+)\{([^{}]*)\}`).FindAllStringSubmatch(css, -1) {
		sel := strings.TrimSpace(m[1])
		for _, decl := range strings.Split(m[2], ";") {
			prop, value, ok := strings.Cut(decl, ":")
			if !ok || strings.TrimSpace(prop) != "color" {
				continue
			}
			value = strings.TrimSpace(value)
			if !checked[value] {
				t.Errorf("%s { color: %s } is not a checked text colour", sel, value)
			}
			if sel == "::placeholder" && strings.Contains(m[2], "opacity: 1") {
				placeholder = true
			}
		}
	}
	if !placeholder {
		t.Error("style.css doesn't give ::placeholder a checked colour at full opacity")
	}
}

// TestFocusVisible checks that the inputs that draw no border of their
// own, the search box's input and the checkbox, show focus with the
// outline every other control uses.
func TestFocusVisible(t *testing.T) {
	css := read(t, "style.css")
	for _, sel := range []string{":focus-visible", ".search:focus-within", `input[type="checkbox"]:focus-visible`} {
		if !strings.Contains(css, sel+" { outline: 2px solid var(--glow); outline-offset: 2px; }") {
			t.Errorf("style.css lacks the focus outline for %s", sel)
		}
	}
}

// TestNoStrayColours checks that every hex colour in style.css is one of
// the palette tokens, so no colour escapes the contrast check.
func TestNoStrayColours(t *testing.T) {
	css := read(t, "style.css")
	allowed := map[string]bool{}
	for _, p := range palettes {
		for _, v := range p {
			allowed[v] = true
		}
	}
	for _, m := range regexp.MustCompile(`#[0-9a-fA-F]{3,8}\b`).FindAllString(css, -1) {
		if !allowed[strings.ToLower(m)] {
			t.Errorf("style.css uses %s, which is not a palette token", m)
		}
	}
}
