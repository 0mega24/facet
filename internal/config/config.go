// Package config reads what the deck shows: built-in keys, then plugins, then the user's file. A later file replaces a
// page, key or source of an earlier one with the same name.
package config

import (
	_ "embed" // the built-in file
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/pelletier/go-toml/v2"

	"github.com/0mega24/facet/internal/draw"
)

// PageCols and PageRows are the size of a page on every deck.
const (
	PageCols = 4
	PageRows = 3
)

// The names with a meaning of their own.
const (
	Home   = "home"
	Locked = "locked"
)

//go:embed builtin.toml
var builtin string

// Config is everything that the deck shows and does.
type Config struct {
	Theme   Theme              `toml:"theme"`
	Desktop Desktop            `toml:"desktop"`
	Deck    Deck               `toml:"deck"`
	Pages   map[string]*Page   `toml:"pages"`
	Keys    map[string]*Key    `toml:"keys"`
	Sources map[string]*Source `toml:"sources"`
}

// Theme is where the colors come from.
type Theme struct {
	From   string            `toml:"from"`   // a value that is a table of colors, such as "lattice.palette"
	Colors map[string]string `toml:"colors"` // colors that stay
	// The path of a picture, such as the wallpaper: each key has the soft colors of its place on it.
	Picture string `toml:"picture"`
}

// Desktop is the source that knows the screen: it gives app, private, fullscreen, locked and awake, and it takes
// "app <id> <command>".
type Desktop struct {
	Source string   `toml:"source"`
	Ignore []string `toml:"ignore"` // apps that change no page
}

// Deck is the device.
type Deck struct {
	Brightness int      `toml:"brightness"`
	Left       []string `toml:"left"`   // the column that never moves
	Saver      string   `toml:"saver"`  // the page of a locked deck that nobody touches
	Side       string   `toml:"side"`   // XL: the page at the right
	Bottom     []string `toml:"bottom"` // XL: the last row
	Dials      []Dial   `toml:"dials"`  // Stream Deck +
}

// Dial is a knob and the part of the strip above it.
type Dial struct {
	Key   string `toml:"key"`   // the slider that it turns
	Turn  string `toml:"turn"`  // or "pages" or "rows"
	Press string `toml:"press"` // an action
	Note  string `toml:"note"`
}

// Page is up to three rows of up to four keys.
type Page struct {
	Title      string     `toml:"title"`
	Icon       string     `toml:"icon"`
	About      string     `toml:"about"`
	Hold       string     `toml:"hold"`  // the action of holding the key that opens it
	Badge      string     `toml:"badge"` // a value on that key
	Rows       [][]string `toml:"rows"`
	Picture    string     `toml:"picture"`    // the path of a picture behind the whole page
	Art        string     `toml:"art"`        // the path of one behind the first three keys of each row
	Left       []string   `toml:"left"`       // instead of the left column of the deck
	Follow     []string   `toml:"follow"`     // apps that open it
	When       string     `toml:"when"`       // and what must be true as well
	Brightness int        `toml:"brightness"` // percent of the normal light

	Cells [][]Cell `toml:"-"`
	Side  []Cell   `toml:"-"`
	If    Expr     `toml:"-"`
	OnOwn Key      `toml:"-"` // the key that opens it
}

// Cell is a place of a page: a part of a key.
type Cell struct {
	Name     string // empty for no key
	Key      *Key
	Part, Of int // of a wide key
	Up       bool
}

// Key is what one key shows and does.
type Key struct {
	Look    `toml:",inline"`
	Type    string  `toml:"type"`    // button, readout, slider, fader, graph, progress
	Set     string  `toml:"set"`     // slider and fader: the action with {to}
	On      string  `toml:"on"`      // when it has the accent
	Needs   string  `toml:"needs"`   // the key is gray without it
	From    string  `toml:"from"`    // a list: one key for each item, as {item...}
	Repeat  bool    `toml:"repeat"`  // a hold presses again and again
	Guest   string  `toml:"guest"`   // when it stands in the last column of Home
	Max     float64 `toml:"max"`     // slider and fader: the level at the end, 100
	Level   string  `toml:"level"`   // progress: the value that the bar shows
	Whole   string  `toml:"whole"`   // progress: the value of a full bar
	Confirm bool    `toml:"confirm"` // a press shows a check mark
	States  []State `toml:"states"`  // the first that is true changes the key
	Hear    string  `toml:"hear"`    // progress: the app whose sound moves it
	IfOn    Expr    `toml:"-"`
	IfNeeds Expr    `toml:"-"`
	IfGuest Expr    `toml:"-"`
}

// Look is the part of a key that a state can change.
type Look struct {
	Icon    string `toml:"icon"`
	Label   string `toml:"label"`
	Value   string `toml:"value"`
	Picture string `toml:"picture"`
	Tint    string `toml:"tint"` // the path of a picture that gives the key its color
	Badge   string `toml:"badge"`
	Look    string `toml:"look"` // on, yellow, red, gray, readout, big
	Press   string `toml:"press"`
	Hold    string `toml:"hold"`
	About   string `toml:"about"`
}

// State is a change of a key.
type State struct {
	When string `toml:"when"`
	Look `toml:",inline"`
	If   Expr `toml:"-"`
}

// With is the look with the fields that the other one has. "none" takes one away.
func (l Look) With(o *Look) Look {
	for _, f := range []struct{ to, from *string }{
		{&l.Icon, &o.Icon},
		{&l.Label, &o.Label},
		{&l.Value, &o.Value},
		{&l.Picture, &o.Picture},
		{&l.Tint, &o.Tint},
		{&l.Badge, &o.Badge},
		{&l.Look, &o.Look},
		{&l.Press, &o.Press},
		{&l.Hold, &o.Hold},
		{&l.About, &o.About},
	} {
		if *f.from == "none" {
			*f.to = ""
		} else if *f.from != "" {
			*f.to = *f.from
		}
	}
	return l
}

// Source is where values come from. It has one of Builtin, Run and File.
type Source struct {
	Builtin string         `toml:"builtin"`
	Run     string         `toml:"run"`  // a program that prints a JSON object per line
	File    string         `toml:"file"` // a JSON or TOML file
	Off     bool           `toml:"off"`
	Options map[string]any `toml:"options"`
	Dir     string         `toml:"-"` // where Run starts
}

// Builtins are the sources that need no program of the user.
func Builtins() []string {
	return []string{"audio", "media", "system", "games", "obs", "shale", "spotify", "vesktop"}
}

// file is one read file, for messages with a line.
type file struct {
	path, text string
}

func (f file) at(section, word, format string, args ...any) error {
	in := section == ""
	line := 1
	for i, text := range strings.Split(f.text, "\n") {
		if trimmed := strings.TrimSpace(text); strings.HasPrefix(trimmed, "[") && !strings.HasPrefix(trimmed, "[\"") {
			in = trimmed == "["+section+"]"
			if in {
				line = i + 1
			}
		}
		if in && word != "" && strings.Contains(text, word) {
			line = i + 1
			break
		}
	}
	return fmt.Errorf("%s:%d: %s", f.path, line, fmt.Sprintf(format, args...))
}

// Files lists the files that Load reads, so a change can be seen.
func Files(path string) []string {
	plugins, _ := filepath.Glob(filepath.Join(filepath.Dir(path), "plugins", "*", "facet.toml"))
	return append(plugins, path)
}

// Load reads all files. A missing user file is no error.
func Load(path string) (*Config, error) {
	c := &Config{Pages: map[string]*Page{}, Keys: map[string]*Key{}, Sources: map[string]*Source{}}
	from := map[string]file{} // who defined "pages.x"
	if err := c.add(file{"builtin.toml", builtin}, "", from); err != nil {
		return nil, err
	}
	for _, p := range Files(path) {
		text, err := os.ReadFile(p)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if err := c.add(file{p, string(text)}, filepath.Dir(p), from); err != nil {
			return nil, err
		}
	}
	return c, c.link(from)
}

func (c *Config) add(f file, dir string, from map[string]file) error {
	var next Config
	in := toml.NewDecoder(strings.NewReader(f.text)).DisallowUnknownFields()
	if err := in.Decode(&next); err != nil {
		if strict, ok := errors.AsType[*toml.StrictMissingError](err); ok && len(strict.Errors) > 0 {
			line, _ := strict.Errors[0].Position()
			return fmt.Errorf("%s:%d: there is no setting %q", f.path, line, strings.Join(strict.Errors[0].Key(), "."))
		}
		if bad, ok := errors.AsType[*toml.DecodeError](err); ok {
			line, _ := bad.Position()
			return fmt.Errorf("%s:%d: %s", f.path, line, strings.TrimPrefix(bad.Error(), "toml: "))
		}
		return fmt.Errorf("%s: %w", f.path, err)
	}
	if next.Theme.From != "" || next.Theme.Colors != nil || next.Theme.Picture != "" {
		c.Theme = next.Theme
	}
	if next.Desktop.Source != "" || next.Desktop.Ignore != nil {
		c.Desktop = next.Desktop
	}
	d := &c.Deck
	if next.Deck.Brightness != 0 {
		d.Brightness = next.Deck.Brightness
	}
	if next.Deck.Left != nil {
		d.Left = next.Deck.Left
	}
	if next.Deck.Saver != "" {
		d.Saver = next.Deck.Saver
	}
	if next.Deck.Side != "" {
		d.Side = next.Deck.Side
	}
	if next.Deck.Bottom != nil {
		d.Bottom = next.Deck.Bottom
	}
	if next.Deck.Dials != nil {
		d.Dials = next.Deck.Dials
	}
	for name, p := range next.Pages {
		c.Pages[name], from["pages."+name] = p, f
		p.Icon = inDir(p.Icon, dir)
	}
	for name, k := range next.Keys {
		c.Keys[name], from["keys."+name] = k, f
		k.Icon = inDir(k.Icon, dir)
		for i := range k.States {
			k.States[i].Icon = inDir(k.States[i].Icon, dir)
		}
	}
	for name, s := range next.Sources {
		c.Sources[name], from["sources."+name] = s, f
		s.Dir = dir
	}
	if f.path != "builtin.toml" {
		from[""] = f
	}
	return nil
}

// inDir makes the path of an icon file that lies next to the file that names it.
func inDir(icon, dir string) string {
	if strings.HasSuffix(icon, ".png") && !filepath.IsAbs(icon) {
		return filepath.Join(dir, icon)
	}
	return icon
}

// link checks all names and joins the pages with their keys.
func (c *Config) link(from map[string]file) error {
	root := from[""]
	if c.Deck.Brightness < 1 || c.Deck.Brightness > 100 {
		return root.at("deck", "brightness", "the brightness is from 1 to 100")
	}
	if s := c.Desktop.Source; s != "" && c.Sources[s] == nil {
		return root.at("desktop", "source", "there is no source %q", s)
	}
	for name, s := range c.Sources {
		if n := count(s.Builtin != "", s.Run != "", s.File != ""); n != 1 && !s.Off {
			return from["sources."+name].at("sources."+name, "", "a source has one of builtin, run and file")
		}
		if s.Builtin != "" && !slices.Contains(Builtins(), s.Builtin) {
			return from["sources."+name].at("sources."+name, "builtin", "there is no built-in source %q", s.Builtin)
		}
	}
	for name, k := range c.Keys {
		if err := c.Check(k); err != nil {
			return from["keys."+name].at("keys."+name, wordOf(err), "%v", err)
		}
	}
	for name, p := range c.Pages {
		f, section := from["pages."+name], "pages."+name
		p.OnOwn = Key{Look: Look{Icon: p.Icon, Label: p.Title, Look: "place", Badge: p.Badge, Press: "page " + name, Hold: p.Hold, About: p.About}}
		if err := c.Check(&p.OnOwn); err != nil {
			return f.at(section, wordOf(err), "%v", err)
		}
		var err error
		if p.If, err = ParseExpr(p.When); err != nil {
			return f.at(section, "when", "%v", err)
		}
		if len(p.Rows) > PageRows {
			return f.at(section, "rows", "there are %d rows, and %d fit", len(p.Rows), PageRows)
		}
	}
	for name, p := range c.Pages {
		f, section := from["pages."+name], "pages."+name
		for _, row := range p.Rows {
			cells, err := c.row(row, PageCols)
			if err != nil {
				return f.at(section, wordOf(err), "%v", err)
			}
			p.Cells = append(p.Cells, cells)
		}
		for len(p.Cells) < PageRows {
			p.Cells = append(p.Cells, make([]Cell, PageCols))
		}
		faders(p.Cells)
		left := p.Left
		if left == nil && p.Picture == "" {
			left = c.Deck.Left
		}
		for _, entry := range left {
			cells, err := c.row([]string{entry}, 1)
			if err != nil {
				return f.at(section, wordOf(err), "%v", err)
			}
			p.Side = append(p.Side, cells[0])
		}
	}
	for _, need := range []string{Home, Locked} {
		if c.Pages[need] == nil {
			return root.at("", "", "there is no page %q", need)
		}
	}
	if s := c.Deck.Saver; s != "" && (c.Pages[s] == nil || c.Pages[s].Picture == "") {
		return root.at("deck", "saver", "there is no page %q with a picture", s)
	}
	if s := c.Deck.Side; s != "" && c.Pages[s] == nil {
		return root.at("deck", "side", "there is no page %q", s)
	}
	if _, err := c.row(c.Deck.Bottom, PageCols); err != nil {
		return root.at("deck", wordOf(err), "%v", err)
	}
	for _, d := range c.Deck.Dials {
		if d.Key != "" && (c.Keys[d.Key] == nil || c.Keys[d.Key].Type != "slider") {
			return root.at("deck", "dials", "there is no slider %q", d.Key)
		}
		if err := c.action(d.Press); err != nil {
			return root.at("deck", "dials", "%v", err)
		}
	}
	return nil
}

// Bottom is the last row of an XL.
func (c *Config) Bottom() []Cell {
	cells, _ := c.row(c.Deck.Bottom, PageCols) // link has checked it
	return cells
}

func count(all ...bool) (n int) {
	for _, is := range all {
		if is {
			n++
		}
	}
	return n
}

// wrong is a fault with the word to look for in the file.
type wrong struct{ word, text string }

func (w wrong) Error() string { return w.text }

func wordOf(err error) string {
	if w, ok := errors.AsType[wrong](err); ok {
		return w.word
	}
	return ""
}

// Check reads the conditions of a key and checks its names. A key that comes while the program runs needs it too.
func (c *Config) Check(k *Key) (err error) {
	types := []string{"", "button", "readout", "slider", "fader", "graph", "progress"}
	if !slices.Contains(types, k.Type) {
		return wrong{"type", fmt.Sprintf("there is no type %q; there are %s", k.Type, strings.Join(types[1:], ", "))}
	}
	if k.Max == 0 {
		k.Max = 100
	}
	for _, e := range []struct {
		word, text string
		to         *Expr
	}{{"on", k.On, &k.IfOn}, {"needs", k.Needs, &k.IfNeeds}, {"guest", k.Guest, &k.IfGuest}} {
		if *e.to, err = ParseExpr(e.text); err != nil {
			return wrong{e.word, err.Error()}
		}
	}
	looks := []*Look{&k.Look}
	for i := range k.States {
		s := &k.States[i]
		if s.If, err = ParseExpr(s.When); err != nil {
			return wrong{"when", err.Error()}
		}
		looks = append(looks, &s.Look)
	}
	for _, l := range looks {
		if l.Icon != "" && l.Icon != "none" && !strings.Contains(l.Icon, "{") && !draw.HasIcon(l.Icon) {
			return wrong{l.Icon, fmt.Sprintf("there is no icon %q; see lucide.dev/icons, or simpleicons.org for brand/<name>", l.Icon)}
		}
		if !slices.Contains([]string{"", "place", "on", "yellow", "red", "gray", "readout", "big", "button"}, l.Look) {
			return wrong{"look", fmt.Sprintf("there is no look %q", l.Look)}
		}
		for _, a := range []string{l.Press, l.Hold} {
			if err := c.action(a); err != nil {
				return err
			}
		}
	}
	return c.action(k.Set)
}

func (c *Config) action(text string) error {
	if text == "" || text == "none" {
		return nil
	}
	verb, rest, _ := strings.Cut(text, " ")
	first, _, _ := strings.Cut(rest, " ")
	switch verb {
	case "run", "keys", "app":
		if rest == "" {
			return wrong{text, fmt.Sprintf("%q needs more words", text)}
		}
	case "page":
		if c.Pages[first] == nil {
			return wrong{text, fmt.Sprintf("there is no page %q", first)}
		}
	case "send":
		if c.Sources[first] == nil {
			return wrong{text, fmt.Sprintf("there is no source %q", first)}
		}
	default:
		return wrong{text, fmt.Sprintf("%q starts with none of run, page, send, app and keys", text)}
	}
	return nil
}

func (c *Config) row(row []string, room int) ([]Cell, error) {
	cells := make([]Cell, 0, room)
	for _, entry := range row {
		if entry == "" {
			cells = append(cells, Cell{})
			continue
		}
		quoted := `"` + entry + `"`
		name, wide, has := strings.Cut(entry, ":")
		width := 1
		if has {
			var err error
			if width, err = strconv.Atoi(wide); err != nil || width < 1 || width > PageCols {
				return nil, wrong{quoted, fmt.Sprintf("%q: a width is from 1 to %d", entry, PageCols)}
			}
		}
		k := c.Keys[name]
		if page, ok := strings.CutPrefix(name, "@"); ok {
			if c.Pages[page] == nil {
				return nil, wrong{quoted, fmt.Sprintf("there is no page %q", page)}
			}
			k = &c.Pages[page].OnOwn
		}
		if k == nil {
			return nil, wrong{quoted, fmt.Sprintf("there is no key %q", name)}
		}
		if width > 1 && slices.Contains([]string{"", "button", "fader"}, k.Type) && k.From == "" {
			return nil, wrong{quoted, fmt.Sprintf("%q: only a slider, a graph, a readout, a progress bar or a list is wider than one key", entry)}
		}
		if width == 1 && (k.Type == "slider" || k.Type == "progress") {
			return nil, wrong{quoted, fmt.Sprintf("%q: a %s needs a width, such as %s:4", entry, k.Type, name)}
		}
		for i := range width {
			cells = append(cells, Cell{Name: name, Key: k, Part: i, Of: width})
		}
	}
	if len(cells) > room {
		word := ""
		if len(row) > 0 {
			word = `"` + row[len(row)-1] + `"`
		}
		return nil, wrong{word, fmt.Sprintf("this row is %d keys wide, and %d fit", len(cells), room)}
	}
	for len(cells) < room {
		cells = append(cells, Cell{})
	}
	return cells, nil
}

// faders finds the upper half of each fader: the same key is below it.
func faders(cells [][]Cell) {
	for y := range len(cells) - 1 {
		for x := range cells[y] {
			if k := cells[y][x].Key; k != nil && k.Type == "fader" {
				cells[y][x].Up = cells[y+1][x].Key == k
			}
		}
	}
}
