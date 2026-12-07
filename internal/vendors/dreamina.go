package vendors

import (
	"context"

	"github.com/Zynoo71/loom/internal/provider"
)

// Dreamina (Jimeng): the local Dreamina CLI. The preset is named after its protocol.
type dreamina struct{ openAICompatible }

func init() {
	register("dreamina", dreamina{}, map[string]provider.Preset{
		string(provider.Dreamina): {Bases: map[provider.Protocol]string{provider.Dreamina: provider.DreaminaCommand}},
	})
	registerTile(Tile{Name: "Dreamina", Group: Local, Logo: "jimeng", Plans: []Plan{{Preset: string(provider.Dreamina), Label: "CLI", Name: "Dreamina"}}})
}

// CLIModels reads a Dreamina CLI's models from its help. Package dreamina sets it: it cannot be imported here, as
// it imports media, which imports this package.
var CLIModels func(ctx context.Context, command string) ([]Model, error)

func (dreamina) Models(ctx context.Context, p *provider.Provider) ([]Model, error) {
	return CLIModels(ctx, p.Bases[provider.Dreamina])
}

// CLICredits is set by package dreamina, as CLIModels is.
var CLICredits func(ctx context.Context, command string) (float64, error)

// Dreamina's images and videos are paid in the account's credits. The CLI signs in on its own: no key.
func (dreamina) Balance(p *provider.Provider) BalanceReader {
	return func(ctx context.Context, _ string) (*Balance, error) {
		credits, err := CLICredits(ctx, p.Bases[provider.Dreamina])
		if err != nil {
			return nil, err
		}
		return &Balance{Currency: provider.Credits, Amount: credits}, nil
	}
}
