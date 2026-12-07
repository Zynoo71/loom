package logos

import (
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// The macOS app's test checks its own table (macos/Sources/Logos.swift) against these files.
func TestNamesAreEveryLogoSorted(t *testing.T) {
	if len(Names) < 30 || !slices.IsSorted(Names) {
		t.Fatalf("Names = %v", Names)
	}
}

// The macOS app draws the logos with CoreSVG, which misreads an arc whose flags run into what follows (a1 1 0
// 00.5.5, as SVG minifiers write it): the logos keep them apart (a1 1 0 0 0 .5 .5), as browsers read either.
func TestArcFlagsApart(t *testing.T) {
	const separators = " ,\t\n"
	leadingNumber := regexp.MustCompile(`^[-+]?(?:\d+\.?\d*|\.\d+)(?:[eE][-+]?\d+)?`)
	pathData := regexp.MustCompile(`\bd="([^"]*)"`)
	arcArguments := regexp.MustCompile(`[Aa]([^A-Za-z]*)`)
	for _, name := range Names {
		svg, _ := os.ReadFile(name + ".svg")
		for _, path := range pathData.FindAllSubmatch(svg, -1) {
			for _, arc := range arcArguments.FindAllSubmatch(path[1], -1) {
				unread := string(arc[1])
				for argumentIndex := 0; ; argumentIndex++ {
					if unread = strings.TrimLeft(unread, separators); unread == "" {
						break
					}
					if isArcFlag(argumentIndex) {
						if len(unread) > 1 && !strings.ContainsRune(separators, rune(unread[1])) {
							t.Errorf("%s: an arc's flags run together: a%s", name, arc[1])
							break
						}
						unread = unread[1:]
						continue
					}
					number := leadingNumber.FindString(unread)
					if number == "" {
						t.Errorf("%s: an arc has %q where a number goes", name, unread)
						break
					}
					unread = unread[len(number):]
				}
			}
		}
	}
}

// An SVG arc takes rx ry x-axis-rotation large-arc-flag sweep-flag x y, and a path may repeat the seven.
func isArcFlag(argumentIndex int) bool {
	const argumentsPerArc, largeArcFlag, sweepFlag = 7, 3, 4
	position := argumentIndex % argumentsPerArc
	return position == largeArcFlag || position == sweepFlag
}
