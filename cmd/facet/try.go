package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

func try() *cobra.Command {
	var out string
	c := &cobra.Command{
		Use: "try [PAGE...]", Short: "Walk through the keys on the real deck and write down which ones work",
		Long: "facet lights one key at a time. Press it, look at what happens, and answer here.\nThe keys do what they always do.",
		RunE: func(c *cobra.Command, pages []string) error {
			t := &trial{ctx: c.Context(), out: c.OutOrStdout(), said: lines(c.InOrStdin())}
			err := t.pages(pages)
			_, _ = ask("light", "-1")
			_, _ = ask("page", "home")
			if len(t.report) == 0 {
				return err
			}
			if err := errors.Join(err, t.write(out)); err != nil {
				return err
			}
			_, err = fmt.Fprintf(t.out, "\n%d work, %d do not, %d skipped. Written to %s\n", t.count["works"], t.count["fails"], t.count["skipped"], out)
			return err
		},
	}
	state := os.Getenv("XDG_STATE_HOME")
	if state == "" {
		state = filepath.Join(os.Getenv("HOME"), ".local/state")
	}
	c.Flags().StringVarP(&out, "output", "o", filepath.Join(state, "facet", "try.md"), "where the result goes")
	return c
}

type trial struct {
	ctx    context.Context //nolint:containedctx // the life of one command
	out    io.Writer
	said   <-chan string
	report []string
	count  map[string]int
	seen   []string // the left column is on every page
}

var errQuit = errors.New("stopped")

func lines(in io.Reader) <-chan string {
	all := make(chan string)
	go func() {
		defer close(all)
		for scan := bufio.NewScanner(in); scan.Scan(); {
			all <- strings.ToLower(strings.TrimSpace(scan.Text()))
		}
	}()
	return all
}

func (t *trial) pages(want []string) error {
	t.count = map[string]int{}
	answer, err := ask("pages")
	if err != nil {
		return err
	}
	if len(want) == 0 {
		want = answer.Pages
	}
	fmt.Fprintln(t.out, "Press the key with the white edge. Then: Enter = it works, n = it does not, r = again.\nInstead of a press: s = skip this key, p = next page, q = stop.")
	for _, page := range want {
		if err := t.page(page); errors.Is(err, errQuit) {
			return nil
		} else if err != nil {
			return err
		}
	}
	return nil
}

func (t *trial) page(page string) error {
	if _, err := ask("page", page); err != nil {
		return err
	}
	time.Sleep(200 * time.Millisecond)
	answer, err := ask("keys")
	if err != nil {
		return err
	}
	fmt.Fprintf(t.out, "\n%s\n", page)
	t.report = append(t.report, "\n## "+page+"\n")
	for i := 0; i < len(answer.Keys); i++ {
		k := answer.Keys[i]
		name := k.Label
		if name == "" {
			name = "Key " + strconv.Itoa(k.Index+1)
		}
		if about := name + k.About; slices.Contains(t.seen, about) {
			continue
		} else if k.Gray {
			t.note("skipped", name, "gray: what it needs does not run")
			continue
		}
		if k.Hold {
			name += " (hold it)"
		}
		fmt.Fprintf(t.out, "  %-24s %s ", name, k.About)
		// The press before can have opened another page.
		if _, err := ask("page", page); err != nil {
			return err
		}
		if _, err := ask("light", strconv.Itoa(k.Index)); err != nil {
			return err
		}
		word, err := t.wait()
		if err != nil {
			return err
		}
		switch word {
		case "p":
			t.note("skipped", name, "and the rest of the page")
			return nil
		case "s":
			t.note("skipped", name, "")
			continue
		}
		fmt.Fprint(t.out, "... did it work? ")
		word, err = t.word()
		switch {
		case err != nil:
			return err
		case word == "r":
			i--
			continue
		case word == "" || strings.HasPrefix(word, "y"):
			t.note("works", name, "")
		case word == "s":
			t.note("skipped", name, "")
		default:
			t.note("fails", name, strings.TrimSpace(strings.TrimPrefix(word, "n")))
		}
		t.seen = append(t.seen, k.Label+k.About)
	}
	return nil
}

func (t *trial) note(what, name, why string) {
	t.count[what]++
	line := fmt.Sprintf("- %s: %s", what, name)
	if why != "" {
		line += " (" + why + ")"
	}
	t.report = append(t.report, line)
}

func (t *trial) word() (string, error) {
	select {
	case word, ok := <-t.said:
		if !ok || word == "q" {
			return "", errQuit
		}
		return word, nil
	case <-t.ctx.Done():
		return "", errQuit
	}
}

// wait waits for the press, or for a word instead of it.
func (t *trial) wait() (string, error) {
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case word, ok := <-t.said:
			if !ok || word == "q" {
				return "", errQuit
			}
			if word == "s" || word == "p" {
				return word, nil
			}
		case <-tick.C:
			answer, err := ask("pressed")
			if err != nil {
				return "", err
			}
			if answer.Kind != "" {
				return "", nil
			}
		case <-t.ctx.Done():
			return "", errQuit
		}
	}
}

func (t *trial) write(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}
	text := "# facet try, " + time.Now().Format("2006-01-02 15:04") + "\n" + strings.Join(t.report, "\n") + "\n"
	return os.WriteFile(path, []byte(text), 0o600)
}
