package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func load(t *testing.T, text string) (*Config, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return Load(path)
}

func TestLoadUserFile(t *testing.T) {
	c, err := load(t, `
[pages.mine]
rows = [["prev", "", "lock"], ["sound:4"]]
[keys.lock]
icon = "lock"
label = "Lock"
press = "run loginctl lock-session"
states = [{ when = "x.y", label = "Off", look = "red" }]
`)
	if err != nil {
		t.Fatal(err)
	}
	row := c.Pages["mine"].Cells[0]
	if row[0].Name != "prev" || row[1].Key != nil || row[2].Key.States[0].Label != "Off" || row[3].Key != nil {
		t.Errorf("row 1 = %+v", row)
	}
	if last := c.Pages["mine"].Cells[1][3]; last.Part != 3 || last.Of != 4 {
		t.Errorf("the last part of the slider = %+v", last)
	}
}

func TestLoadFaults(t *testing.T) {
	for name, test := range map[string]struct{ text, want string }{
		"syntax":          {"\n[pages.x\n", ":2: "},
		"unknown field":   {"[keys.x]\nicon = \"lock\"\ncolour = \"red\"\n", `:3: there is no setting "keys.x.colour"`},
		"unknown key":     {"[pages.x]\nrows = [\n  [\"prev\"],\n  [\"pley\"],\n]\n", `:4: there is no key "pley"`},
		"unknown page":    {"[pages.x]\nrows = [[\"@nope\"]]\n", `:2: there is no page "nope"`},
		"wide row":        {"[pages.x]\nrows = [[\"sound:4\", \"prev\"]]\n", `:2: this row is 5 keys wide, and 4 fit`},
		"many rows":       {"[pages.x]\nrows = [[], [], [], []]\n", `:2: there are 4 rows, and 3 fit`},
		"wide button":     {"[pages.x]\nrows = [[\"prev:2\"]]\n", `only a slider`},
		"slider of one":   {"[pages.x]\nrows = [[\"sound\"]]\n", `a slider needs a width, such as sound:4`},
		"unknown icon":    {"[keys.x]\nicon = \"lokc\"\n", `:2: there is no icon "lokc"`},
		"unknown action":  {"[keys.x]\nlabel = \"X\"\npress = \"start me\"\n", `:3: "start me" starts with none of`},
		"unknown source":  {"[keys.x]\npress = \"send nope up\"\n", `:2: there is no source "nope"`},
		"condition":       {"[keys.x]\non = \"a b\"\n", `:2: "a b" is no condition`},
		"unknown builtin": {"[sources.x]\nbuiltin = \"adio\"\n", `:2: there is no built-in source "adio"`},
		"saver":           {"[deck]\nsaver = \"home\"\n", `:2: there is no page "home" with a picture`},
		"two sources":     {"[sources.x]\nrun = \"a\"\nfile = \"b\"\n", `:1: a source has one of`},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := load(t, test.text)
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Errorf("Load() = %v, want %s", err, test.want)
			}
		})
	}
}

type values map[string]any

func (v values) Value(path string) any { return v[path] }

func TestExpr(t *testing.T) {
	v := values{"a.yes": true, "a.no": false, "a.name": "FiiO BTR5", "a.load": 91.4, "a.list": []any{}, "a.zero": 0.0}
	for text, want := range map[string]bool{
		"": false, "a.yes": true, "a.no": false, "!a.no": true, "a.gone": false, "!a.gone": true, "a.list": false, "a.zero": false,
		"a.name=FiiO BTR5": true, "a.name~fiio": true, "!a.name~fiio": false, "a.load>90": true, "a.load<90": false,
		"a.gone<90": false, "a.yes and a.no": false, "a.yes and a.load=91": true,
	} {
		e, err := ParseExpr(text)
		if err != nil {
			t.Fatal(err)
		}
		if got := e.True(v); got != want {
			t.Errorf("%q = %v, want %v", text, got, want)
		}
	}
}

// A title comes from a web page, so it must stay one word of a command.
func TestFill(t *testing.T) {
	v := values{"m.title": `it's $(reboot)`, "m.at": 72.4, "to": 40.0, "m.size": 126e9}
	for _, test := range []struct {
		text, want string
		quote      func(string) string
	}{
		{"{m.at|time} of {m.gone}", "1:12 of ", nil},
		{"{m.size|size}", "126 GB", nil},
		{"notify {m.title}", `notify 'it'\''s $(reboot)'`, Quote},
		{"set {to}; { true; }; awk '{print}' ${HOME}", "set '40'; { true; }; awk '{print}' ${HOME}", Quote},
	} {
		if got := Fill(test.text, v, test.quote); got != test.want {
			t.Errorf("Fill(%q) = %q, want %q", test.text, got, test.want)
		}
	}
}

func TestExamples(t *testing.T) {
	if _, err := Load("../../examples/config.toml"); err != nil {
		t.Error(err)
	}
}
