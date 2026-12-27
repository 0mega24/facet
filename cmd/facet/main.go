// facet shows pages of keys on a Stream Deck.
package main

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/0mega24/facet/internal/config"
	"github.com/0mega24/facet/internal/deck"
	"github.com/0mega24/facet/internal/hid"
	"github.com/0mega24/facet/internal/source"
)

func main() {
	log.SetFlags(0)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := root().ExecuteContext(ctx)
	stop()
	if err != nil {
		log.Fatalf("facet: %v", err)
	}
}

func root() *cobra.Command {
	var path string
	c := &cobra.Command{
		Use: "facet", Short: "Pages of keys on a Stream Deck, in the colors of the desktop",
		Long: "Without a command, facet shows the pages of ~/.config/facet/config.toml on the deck.",
		Args: cobra.NoArgs, SilenceUsage: true, SilenceErrors: true,
		RunE: func(c *cobra.Command, _ []string) error {
			return serve(c.Context(), path, hid.Open)
		},
	}
	home := os.Getenv("HOME")
	usual := filepath.Join(cmp.Or(os.Getenv("XDG_CONFIG_HOME"), home+"/.config"), "facet", "config.toml")
	c.PersistentFlags().StringVarP(&path, "config", "c", usual, "the file with your pages")
	c.AddCommand(page(), do(), put(), drop(), values(), check(&path), preview(&path), sim(&path), try(), spotify())
	return c
}

func serve(ctx context.Context, path string, open func() (*hid.Deck, error)) error {
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	app, err := deck.New(ctx, path, open)
	if err != nil {
		return err
	}
	if err := app.Listen(ctx, deck.Socket()); err != nil {
		return err
	}
	app.Run(ctx)
	return nil
}

func ask(what string, args ...string) (*deck.Answer, error) {
	return deck.Ask(deck.Socket(), &deck.Request{Do: what, Args: args})
}

func page() *cobra.Command {
	return &cobra.Command{
		Use: "page NAME", Short: "Open a page", Args: cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			_, err := ask("page", args...)
			return err
		},
	}
}

func do() *cobra.Command {
	return &cobra.Command{
		Use: "do ACTION", Short: "Do what a key would, such as \"send audio mute\"", Args: cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			_, err := ask("do", args...)
			return err
		},
	}
}

func put() *cobra.Command {
	var k config.Key
	var stay string
	c := &cobra.Command{
		Use: "put NAME", Short: "Show a guest key on Home, such as the progress of a build", Args: cobra.ExactArgs(1),
		Example: `  facet put build --value 62% --label app --for 10m
  facet put disk --icon triangle-alert --label "Disk full" --look yellow --press "run baobab"`,
		RunE: func(_ *cobra.Command, args []string) error {
			if k.Value != "" {
				k.Type = "readout"
			}
			_, err := deck.Ask(deck.Socket(), &deck.Request{Do: "put", Args: []string{args[0], stay}, Key: &k})
			return err
		},
	}
	f := c.Flags()
	f.StringVar(&k.Label, "label", "", "the word below")
	f.StringVar(&k.Value, "value", "", "a number or short text; the key then only tells something")
	f.StringVar(&k.Icon, "icon", "", "a Lucide icon, or brand/<name>")
	f.StringVar(&k.Look.Look, "look", "", "on, yellow, red or gray")
	f.StringVar(&k.Press, "press", "", "what a press does, such as \"run make\"")
	f.StringVar(&stay, "for", "", "how long it stays, such as 10m; without it, until facet drop")
	return c
}

func drop() *cobra.Command {
	return &cobra.Command{
		Use: "drop NAME", Short: "Take a guest key away", Args: cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			_, err := ask("drop", args...)
			return err
		},
	}
}

func values() *cobra.Command {
	return &cobra.Command{
		Use: "values", Short: "Print every value that a key can show", Args: cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			answer, err := ask("values")
			if err != nil {
				return err
			}
			out := json.NewEncoder(c.OutOrStdout())
			out.SetIndent("", "  ")
			return out.Encode(answer.Values)
		},
	}
}

func spotify() *cobra.Command {
	return &cobra.Command{
		Use: "spotify CLIENT-ID", Short: "Let the Like key know and change your likes", Args: cobra.ExactArgs(1),
		Long: "Make an app at https://developer.spotify.com/dashboard with the Web API and the redirect URI\n" +
			source.SpotifyBack + "\nand give its Client ID here. A browser opens, and you say yes once.",
		RunE: func(c *cobra.Command, args []string) error {
			err := source.NewSpotify().Login(c.Context(), args[0], func(address string) {
				fmt.Fprintln(c.OutOrStdout(), "Say yes in the browser:", address)
				_ = source.Spawn(c.Context(), "xdg-open "+config.Quote(address))
			})
			if err != nil {
				return err
			}
			fmt.Fprintln(c.OutOrStdout(), "Done.")
			_, _ = ask("do", "send spotify check") // facet may not run yet
			return nil
		},
	}
}

func check(path *string) *cobra.Command {
	return &cobra.Command{
		Use: "check", Short: "Check your file without a deck", Args: cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			cfg, err := config.Load(*path)
			if err != nil {
				return err
			}
			_, err = fmt.Fprintf(c.OutOrStdout(), "%d pages and %d keys, no faults\n", len(cfg.Pages), len(cfg.Keys))
			return err
		},
	}
}
