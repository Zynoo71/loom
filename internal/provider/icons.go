package provider

import (
	"net/url"
	"regexp"
	"slices"

	"github.com/Zynoo71/loom/internal/logos"
)

// An uploaded icon's path is relative to providers.json, and of one of the image types the admin UI accepts.
var IconFilePattern = regexp.MustCompile(`^icons/[A-Za-z0-9][A-Za-z0-9._-]*\.(png|jpg|jpeg|webp|gif|svg)$`)

func isValidIcon(icon string) bool {
	if slices.Contains(logos.Names, icon) || IconFilePattern.MatchString(icon) {
		return true
	}
	iconURL, err := url.Parse(icon)
	return err == nil && (iconURL.Scheme == "https" || iconURL.Scheme == "http") && iconURL.Host != ""
}
