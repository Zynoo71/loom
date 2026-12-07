package known

import (
	"slices"
	"testing"

	"github.com/Zynoo71/loom/internal/logos"
)

func TestEveryAgentLogoIsBundled(t *testing.T) {
	for _, a := range Agents {
		if !slices.Contains(logos.Names, a.Logo) {
			t.Errorf("%s: no logo %q", a.Name, a.Logo)
		}
	}
}
