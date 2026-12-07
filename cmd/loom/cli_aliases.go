package main

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/Zynoo71/loom/internal/client"
	"github.com/Zynoo71/loom/internal/provider"
)

const aliasUsage = `usage:
  loom aliases [--json]
  loom alias <name> [--json]
  loom alias set <name> <provider/model> [<fallback>…] [--json]
  loom alias rm <name> [--json]`

const priceUsage = `usage:
  loom prices [--json]
  loom price <provider/model> [--json]
  loom price set <provider/model> in=<n> out=<n> [cache_read=<n>] [cache_write=<n>] [currency=USD|CNY] [unit=mtok] [--json]
  loom price rm <provider/model> [--json]`

func (x *cli) listAliases(ctx context.Context, args []string) int {
	if hasHelpFlag(args) {
		return x.helpText(aliasUsage)
	}
	if len(args) > 0 {
		return x.usageErr("usage: loom aliases [--json]")
	}
	_, edit, err := x.startEdit(ctx)
	if err != nil {
		return x.fail(err)
	}
	aliases, err := edit.Aliases()
	if err != nil {
		return x.fail(err)
	}
	if x.asJSON {
		return x.printJSONValue(map[string]any{"aliases": aliases})
	}
	if len(aliases) == 0 {
		x.println(muted("no aliases yet · add one: loom alias set <name> <provider/model>…"))
		return exitOK
	}
	x.print(client.AliasesTable(aliases))
	return exitOK
}

func (x *cli) runAliasCommand(ctx context.Context, args []string) int {
	if hasHelpFlag(args) {
		return x.helpText(aliasUsage)
	}
	if len(args) == 0 {
		return x.usageErr("%s", aliasUsage)
	}
	switch args[0] {
	case "set":
		return x.setAlias(ctx, args[1:])
	case "rm":
		return x.removeAlias(ctx, args[1:])
	}
	if len(args) > 1 || strings.HasPrefix(args[0], "-") {
		return x.usageErr("%s", aliasUsage)
	}
	return x.showAlias(ctx, args[0])
}

func (x *cli) showAlias(ctx context.Context, name string) int {
	_, edit, err := x.startEdit(ctx)
	if err != nil {
		return x.fail(err)
	}
	aliases, err := edit.Aliases()
	if err != nil {
		return x.fail(err)
	}
	index := slices.IndexFunc(aliases, func(a client.Alias) bool { return a.Name == name })
	if index < 0 {
		return x.fail(fmt.Errorf("no alias %q", name))
	}
	if x.asJSON {
		return x.printJSONValue(aliases[index])
	}
	x.print(client.AliasesTable([]client.Alias{aliases[index]}))
	return exitOK
}

func (x *cli) setAlias(ctx context.Context, args []string) int {
	if len(args) < 2 {
		return x.usageErr("usage: loom alias set <name> <provider/model> [<fallback>…]")
	}
	name, models := args[0], args[1:]
	_, edit, err := x.startEdit(ctx)
	if err != nil {
		return x.fail(err)
	}
	if err := edit.SetAlias(name, models); err != nil {
		return x.fail(err)
	}
	if err := edit.Save(x.loom); err != nil {
		return x.fail(err)
	}
	if x.asJSON {
		return x.printJSONValue(client.Alias{Name: name, Models: models})
	}
	x.println(ok("✓"), bold(name), muted("→"), strings.Join(models, " → "))
	return exitOK
}

func (x *cli) removeAlias(ctx context.Context, args []string) int {
	if len(args) != 1 {
		return x.usageErr("usage: loom alias rm <name>")
	}
	name := args[0]
	_, edit, err := x.startEdit(ctx)
	if err != nil {
		return x.fail(err)
	}
	removed, err := edit.RemoveAlias(name)
	if err != nil {
		return x.fail(err)
	}
	if !removed {
		return x.fail(fmt.Errorf("no alias %q", name))
	}
	if err := edit.Save(x.loom); err != nil {
		return x.fail(err)
	}
	if x.asJSON {
		return x.printJSONValue(map[string]string{"removed": name})
	}
	x.println(ok("✓"), "removed alias", name)
	return exitOK
}

func (x *cli) listPrices(ctx context.Context, args []string) int {
	if hasHelpFlag(args) {
		return x.helpText(priceUsage)
	}
	if len(args) > 0 {
		return x.usageErr("usage: loom prices [--json]")
	}
	_, edit, err := x.startEdit(ctx)
	if err != nil {
		return x.fail(err)
	}
	entries, err := edit.Prices()
	if err != nil {
		return x.fail(err)
	}
	if x.asJSON {
		return x.printJSONValue(map[string]any{"prices": entries})
	}
	if len(entries) == 0 {
		x.println(muted("no custom prices set · add one: loom price set <provider/model> in=<n> out=<n> [currency=USD]"))
		return exitOK
	}
	x.print(client.PricesTable(entries))
	return exitOK
}

func (x *cli) runPriceCommand(ctx context.Context, args []string) int {
	if hasHelpFlag(args) {
		return x.helpText(priceUsage)
	}
	if len(args) == 0 {
		return x.usageErr("%s", priceUsage)
	}
	switch args[0] {
	case "set":
		return x.setPrice(ctx, args[1:])
	case "rm":
		return x.removePrice(ctx, args[1:])
	}
	if len(args) > 1 || strings.HasPrefix(args[0], "-") {
		return x.usageErr("%s", priceUsage)
	}
	return x.showPrice(ctx, args[0])
}

func (x *cli) showPrice(ctx context.Context, model string) int {
	_, edit, err := x.startEdit(ctx)
	if err != nil {
		return x.fail(err)
	}
	entries, err := edit.Prices()
	if err != nil {
		return x.fail(err)
	}
	index := slices.IndexFunc(entries, func(e client.PriceEntry) bool { return e.Model == model })
	if index < 0 {
		return x.fail(fmt.Errorf("no custom price for %q", model))
	}
	if x.asJSON {
		return x.printJSONValue(entries[index])
	}
	x.print(client.PricesTable([]client.PriceEntry{entries[index]}))
	return exitOK
}

func parseNonNegativeFloat(value string) (float64, bool) {
	parsed, err := strconv.ParseFloat(value, 64)
	if err != nil || math.IsNaN(parsed) || math.IsInf(parsed, 0) || parsed < 0 {
		return 0, false
	}
	return parsed, true
}

func (x *cli) setPrice(ctx context.Context, args []string) int {
	if len(args) < 3 {
		return x.usageErr("usage: loom price set <provider/model> in=<n> out=<n> [cache_read=<n>] [cache_write=<n>] [currency=USD|CNY] [unit=mtok]")
	}
	model, assignments := args[0], args[1:]
	price := provider.Price{Unit: provider.UnitMillionTokens, Currency: "USD"}
	var hasIn, hasOut bool
	for _, assignment := range assignments {
		field, value, ok := strings.Cut(assignment, "=")
		if !ok {
			return x.usageErr("%q: fields must be k=v", assignment)
		}
		switch field {
		case "in":
			parsed, valid := parseNonNegativeFloat(value)
			if !valid {
				return x.usageErr("in=%q must be a finite non-negative number", value)
			}
			price.In, hasIn = parsed, true
		case "out":
			parsed, valid := parseNonNegativeFloat(value)
			if !valid {
				return x.usageErr("out=%q must be a finite non-negative number", value)
			}
			price.Out, hasOut = parsed, true
		case "cache_read":
			parsed, valid := parseNonNegativeFloat(value)
			if !valid {
				return x.usageErr("cache_read=%q must be a finite non-negative number", value)
			}
			price.CacheRead = &parsed
		case "cache_write":
			parsed, valid := parseNonNegativeFloat(value)
			if !valid {
				return x.usageErr("cache_write=%q must be a finite non-negative number", value)
			}
			price.CacheWrite = &parsed
		case "currency":
			price.Currency = strings.ToUpper(value)
		case "unit":
			price.Unit = value
		default:
			return x.usageErr("unknown price field %q; use in, out, cache_read, cache_write, currency, unit", field)
		}
	}
	if !hasIn || !hasOut {
		return x.usageErr("both in=<n> and out=<n> are required")
	}
	_, edit, err := x.startEdit(ctx)
	if err != nil {
		return x.fail(err)
	}
	if err := edit.SetPrice(model, price); err != nil {
		return x.fail(err)
	}
	if err := edit.Save(x.loom); err != nil {
		return x.fail(err)
	}
	if x.asJSON {
		return x.printJSONValue(client.PriceEntry{Model: model, Price: price})
	}
	x.println(ok("✓"), "price set for", bold(model), muted(fmt.Sprintf("in %g / out %g %s per %s", price.In, price.Out, price.Currency, price.Unit)))
	return exitOK
}

func (x *cli) removePrice(ctx context.Context, args []string) int {
	if len(args) != 1 {
		return x.usageErr("usage: loom price rm <provider/model>")
	}
	model := args[0]
	_, edit, err := x.startEdit(ctx)
	if err != nil {
		return x.fail(err)
	}
	removed, err := edit.RemovePrice(model)
	if err != nil {
		return x.fail(err)
	}
	if !removed {
		return x.fail(fmt.Errorf("no custom price for %q", model))
	}
	if err := edit.Save(x.loom); err != nil {
		return x.fail(err)
	}
	if x.asJSON {
		return x.printJSONValue(map[string]string{"removed": model})
	}
	x.println(ok("✓"), "removed price for", model)
	return exitOK
}
