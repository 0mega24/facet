# facet

Pages of keys on an Elgato Stream Deck. Go, Linux hidraw, no cgo. README.md is the manual of the file format.
Status: new; tested on fake decks (`internal/fakedeck`), see the README note.

## Build and test
- `make check` is the merge gate; `make test deck` is the VM test (needs KVM, about 40 s; for sources, USB and the package).
- A change of looks (draw, colors, sizes, speeds): draw the page, run `make test RUN=TestSong`, and show it with `make live`.
  Collect such changes in one pull request; `make check` once at its end. No VM test, no desktop test.
- See a change: `go run ./cmd/facet preview --values examples/values.json -c examples/config.toml DIR`, then look at the
  pictures. `facet sim` is a deck in the browser; its keys run real commands.
- After a go.mod change: `make tidy`, then the new `vendorHash` in nix/package.nix (`nix build` prints it).

## Rules for this repo
- One goroutine owns all state (`internal/deck`). Sources and commands talk to it through channels.
- A tile (`draw.Tile`) is a comparable value: an equal tile is not drawn or sent again.
- Text from outside (titles, names) goes into a shell only through `config.Quote`.
- While the desktop source says locked, or nothing, only the page `locked` shows. Do not weaken this.
- `internal/fakedeck` follows Elgato's documentation, not what `internal/hid` happens to send.
- A new key, page or source of general use goes in `internal/config/builtin.toml`; a personal one does not.
- The fonts and the name tables in `internal/draw/fonts` come from pinned releases, named in fonts.go.
