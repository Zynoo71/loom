// Package logos is the brand logos the macOS app shows for providers and models (it bundles the SVG files;
// macos/Sources/Logos.swift names them and picks one), and their license. They come from LobeHub Icons (MIT);
// the marks belong to their owners. claudecode.svg is Claude's mark on the orange tile of the Claude app icon.
// antigravity.svg is LobeHub's antigravity-color drawn by librsvg into a PNG it holds: its colours are blurs under a
// mask, which CoreSVG draws blurred at the edges and without the blurs.
package logos

import (
	"embed"
	"io/fs"
	"strings"
)

//go:embed *.svg LICENSE
var Files embed.FS

// Names are the logos a provider's "icon" may name: the SVG files' names, sorted (as fs.Glob lists them).
var Names = func() []string {
	svgs, _ := fs.Glob(Files, "*.svg")
	names := make([]string, len(svgs))
	for i, svgFile := range svgs {
		names[i] = strings.TrimSuffix(svgFile, ".svg")
	}
	return names
}()
