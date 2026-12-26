package main

import (
	"context"
	_ "embed" // the page of the simulator
	"encoding/json"
	"fmt"
	"image/png"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/spf13/cobra"

	"github.com/0mega24/facet/internal/deck"
	"github.com/0mega24/facet/internal/fakedeck"
	"github.com/0mega24/facet/internal/hid"
)

// fake makes a deck in this process, and the function that opens it.
func fake(model string) (*fakedeck.Deck, func() (*hid.Deck, error), error) {
	m, ok := hid.ModelNamed(model)
	if !ok {
		return nil, nil, fmt.Errorf("there is no model %q; there are mk2, xl and plus", model)
	}
	f := fakedeck.New(&m)
	return f, func() (*hid.Deck, error) { return hid.New(f, &m), nil }, nil
}

func preview(path *string) *cobra.Command {
	var model, sample string
	var wait time.Duration
	c := &cobra.Command{
		Use: "preview FOLDER", Short: "Write a picture of every page, without a deck", Args: cobra.ExactArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			f, open, err := fake(model)
			if err != nil {
				return err
			}
			ctx, stop := context.WithCancel(c.Context())
			defer stop()
			app, err := deck.New(ctx, *path, open)
			if err != nil {
				return err
			}
			if sample != "" {
				text, err := os.ReadFile(sample)
				if err != nil {
					return err
				}
				var values map[string]map[string]any
				if err := json.Unmarshal(text, &values); err != nil {
					return fmt.Errorf("%s: %w", sample, err)
				}
				app.Pretend(values)
			} else {
				app.Collect(wait)
			}
			if err := os.MkdirAll(args[0], 0o750); err != nil {
				return err
			}
			for _, name := range app.PageNames() {
				if err := save(f, filepath.Join(args[0], name+".png"), func() { app.DrawPage(name) }); err != nil {
					return err
				}
			}
			return nil
		},
	}
	c.Flags().StringVar(&model, "model", "mk2", "mk2, xl or plus")
	c.Flags().StringVar(&sample, "values", "", "a JSON file with values, as facet values prints them, instead of your own")
	c.Flags().DurationVar(&wait, "wait", 3*time.Second, "how long to collect your values")
	return c
}

func save(f *fakedeck.Deck, path string, show func()) error {
	show()
	if fault := f.State().Fault; fault != "" {
		return fmt.Errorf("the fake deck did not understand a report: %s", fault)
	}
	out, err := os.Create(path)
	if err != nil {
		return err
	}
	if err := png.Encode(out, f.Picture()); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

//go:embed sim.html
var simPage []byte

func sim(path *string) *cobra.Command {
	var model, address string
	c := &cobra.Command{
		Use: "sim", Short: "Show the deck in a browser; its keys work", Args: cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			f, open, err := fake(model)
			if err != nil {
				return err
			}
			server := &http.Server{Addr: address, Handler: simulator(f), ReadHeaderTimeout: 5 * time.Second}
			context.AfterFunc(c.Context(), func() { _ = server.Close() })
			failed := make(chan error, 1)
			go func() { failed <- server.ListenAndServe() }()
			fmt.Fprintf(c.OutOrStdout(), "http://%s\n", address)
			ctx, stop := context.WithCancel(c.Context())
			defer stop()
			go func() {
				if err := <-failed; c.Context().Err() == nil {
					fmt.Fprintln(c.ErrOrStderr(), err)
					stop()
				}
			}()
			return serve(ctx, *path, open)
		},
	}
	c.Flags().StringVar(&model, "model", "mk2", "mk2, xl or plus")
	c.Flags().StringVar(&address, "listen", "127.0.0.1:8472", "the address of the page")
	return c
}

func simulator(f *fakedeck.Deck) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(simPage) })
	mux.HandleFunc("GET /model", func(w http.ResponseWriter, _ *http.Request) { _ = json.NewEncoder(w).Encode(f.Model) })
	mux.HandleFunc("GET /deck.png", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Cache-Control", "no-store")
		_ = png.Encode(w, f.Picture())
	})
	mux.HandleFunc("POST /{what}/{index}/{value}", func(w http.ResponseWriter, r *http.Request) {
		index, err := strconv.Atoi(r.PathValue("index"))
		value, err2 := strconv.Atoi(r.PathValue("value"))
		if err != nil || err2 != nil {
			http.Error(w, "not a number", http.StatusBadRequest)
			return
		}
		do := map[string]func() error{
			"key":  func() error { return f.Press(index, value != 0) },
			"dial": func() error { return f.Turn(index, min(max(value, -9), 9)) },
			"push": func() error { return f.PressDial(index, value != 0) },
		}[r.PathValue("what")]
		if do == nil {
			http.NotFound(w, r)
			return
		}
		if err := do(); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
		}
	})
	// The keys run commands, so another web page must not press them.
	return http.NewCrossOriginProtection().Handler(onlyLocal(mux))
}

// onlyLocal refuses a name that an outside page has pointed to this machine.
func onlyLocal(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		here, _ := r.Context().Value(http.LocalAddrContextKey).(interface{ String() string })
		if here == nil || r.Host != here.String() {
			http.Error(w, "open the address that facet sim prints", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}
