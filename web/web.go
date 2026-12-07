// Package web holds Depot's web page: index.html (a template that gets
// the installation's title), style.css, the logo favicon.svg, the app
// icons, the fonts, and the bundled script dist/app.js, which "make web"
// builds from src/.
package web

import "embed"

// Files holds index.html, style.css, favicon.svg, icons/ (the app icons),
// fonts/ (the woff2 files and their licenses) and dist/app.js (dist/
// holds only a placeholder until the bundle is built).
//
// Browsers keep font files for a year, so a changed font goes in under a
// new file name.
//
// The icons are drawn from favicon.svg with ImageMagick by "make icons".
// The maskable icon draws the logo inside the circle of 40 % radius, the
// part that Android's masks always show, on a square of the background
// colour.
//
//go:embed index.html style.css favicon.svg icons fonts all:dist
var Files embed.FS
