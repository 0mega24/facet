package source

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

type game struct {
	kind, id, name string
	played         int64 // Unix seconds
	pack, version  string
	minecraft      string
}

// saved is what stays between two runs, since a walk through all games takes seconds.
type saved struct {
	Checked   int64
	PrismSize float64
	SteamSize float64
	Updates   []update
	Skipped   map[string]string // the version that the user does not want, by instance
}

type update struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Have      string `json:"have"`
	Version   string `json:"version"`
	VersionID string `json:"version_id"`
	Minecraft string `json:"minecraft"` // only when the update changes it
}

// games reads the libraries of Prism Launcher and Steam. It gives recent (kind, id, name), prism_size, steam_size (bytes)
// and updates (id, name, have, version, minecraft) of packs from Modrinth. It takes "skip ID": forget this update.
//
// Options: prism and steam (folders), pin and hide (names of games).
func games(o options) Func {
	prism := o.path("prism", "~/.local/share/PrismLauncher")
	steam := o.path("steam", "~/.local/share/Steam")
	pin, hide := o.list("pin"), o.list("hide")
	api := "https://api.modrinth.com/v2"
	if other, ok := o["modrinth"].(string); ok {
		api = other
	}
	return func(ctx context.Context, emit func(map[string]any), commands <-chan Command) error {
		file := filepath.Join(cacheDir(), "games.json")
		var s saved
		if text, err := os.ReadFile(file); err == nil {
			_ = json.Unmarshal(text, &s) // a broken cache is made again
		}
		results := make(chan saved, 1)
		busy := false
		tick := time.NewTicker(10 * time.Second)
		defer tick.Stop()
		show := func() []game {
			all := append(prismGames(prism), steamGames(steam)...)
			emit(s.values(all, pin, hide))
			return all
		}
		for {
			all := show()
			if !busy && time.Since(time.Unix(s.Checked, 0)) > 6*time.Hour {
				busy = true
				go func() { results <- check(ctx, api, prism, steam, all) }()
			}
			select {
			case <-tick.C:
			case next := <-results:
				busy = false
				next.Skipped = s.Skipped
				s = next
				if err := s.write(file); err != nil {
					return err
				}
			case c := <-commands:
				err := s.skip(c.Words)
				if err == nil {
					err = s.write(file)
				}
				c.Done(err)
			case <-ctx.Done():
				return nil
			}
		}
	}
}

func (s *saved) write(file string) error {
	text, err := json.Marshal(s)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return err
	}
	return os.WriteFile(file, text, 0o600)
}

func (s *saved) skip(words []string) error {
	if len(words) != 2 || words[0] != "skip" {
		return errors.New(`games takes "skip <instance>"`)
	}
	for _, u := range s.Updates {
		if u.ID == words[1] {
			if s.Skipped == nil {
				s.Skipped = map[string]string{}
			}
			s.Skipped[u.ID] = u.VersionID
			return nil
		}
	}
	return fmt.Errorf("there is no update for %q", words[1])
}

func (s *saved) values(all []game, pin, hide []string) map[string]any {
	rank := func(g game) int {
		if i := slices.Index(pin, g.name); i >= 0 {
			return i
		}
		return len(pin)
	}
	all = slices.DeleteFunc(all, func(g game) bool { return slices.Contains(hide, g.name) || g.played == 0 && rank(g) == len(pin) })
	slices.SortFunc(all, func(a, b game) int { return cmp.Or(cmp.Compare(rank(a), rank(b)), cmp.Compare(b.played, a.played)) })
	recent := []any{}
	for _, g := range all[:min(len(all), 12)] {
		recent = append(recent, map[string]any{"kind": g.kind, "id": g.id, "name": g.name, "played": g.played})
	}
	updates := []any{}
	for _, u := range s.Updates {
		if s.Skipped[u.ID] != u.VersionID {
			updates = append(updates, map[string]any{"id": u.ID, "name": u.Name, "have": u.Have, "version": u.Version, "minecraft": u.Minecraft})
		}
	}
	v := map[string]any{"recent": recent, "updates": updates, "prism_size": nil, "steam_size": nil}
	if s.Checked > 0 {
		v["prism_size"], v["steam_size"] = s.PrismSize, s.SteamSize
	}
	return v
}

func check(ctx context.Context, api, prism, steam string, all []game) saved {
	s := saved{Checked: time.Now().Unix(), PrismSize: size(ctx, prism), SteamSize: steamSize(steam)}
	for _, g := range all {
		if g.pack == "" {
			continue
		}
		u, err := newer(ctx, api, &g)
		if err != nil {
			log.Printf("update of a pack: %v", err)
		} else if u != nil {
			s.Updates = append(s.Updates, *u)
		}
	}
	return s
}

// newer asks Modrinth for a release after the one that is there.
func newer(ctx context.Context, api string, g *game) (*update, error) {
	text, err := download(ctx, api+"/project/"+url.PathEscape(g.pack)+"/version", 8<<20)
	if err != nil {
		return nil, err
	}
	var versions []struct {
		ID        string
		Number    string    `json:"version_number"`
		Type      string    `json:"version_type"`
		Published time.Time `json:"date_published"`
		Minecraft []string  `json:"game_versions"`
	}
	if err := json.Unmarshal(text, &versions); err != nil {
		return nil, fmt.Errorf("versions of a pack: %w", err)
	}
	var have time.Time
	old := ""
	for _, v := range versions {
		if v.ID == g.version {
			have, old = v.Published, v.Number
		}
	}
	if have.IsZero() {
		return nil, nil // not a version that Modrinth knows, so nothing to compare
	}
	var found *update
	for _, v := range versions {
		if v.Type == "release" && v.Published.After(have) {
			have = v.Published
			found = &update{ID: g.id, Name: g.name, Have: old, Version: v.Number, VersionID: v.ID}
			if len(v.Minecraft) > 0 && !slices.Contains(v.Minecraft, g.minecraft) {
				found.Minecraft = v.Minecraft[len(v.Minecraft)-1]
			}
		}
	}
	return found, nil
}

func prismGames(dir string) []game {
	files, _ := filepath.Glob(filepath.Join(dir, "instances", "*", "instance.cfg"))
	var all []game
	for _, file := range files {
		v, err := ini(file)
		if err != nil {
			continue
		}
		at := filepath.Dir(file)
		milli, _ := strconv.ParseInt(v["lastLaunchTime"], 10, 64)
		g := game{kind: "prism", id: filepath.Base(at), name: cmp.Or(v["name"], filepath.Base(at)), played: milli / 1000}
		if v["ManagedPackType"] == "modrinth" {
			g.pack, g.version, g.minecraft = v["ManagedPackID"], v["ManagedPackVersionID"], minecraft(filepath.Join(at, "mmc-pack.json"))
		}
		all = append(all, g)
	}
	return all
}

// ini reads the lines name=value.
func ini(file string) (map[string]string, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	v := map[string]string{}
	in := bufio.NewScanner(f)
	for in.Scan() {
		if name, value, ok := strings.Cut(in.Text(), "="); ok {
			v[name] = strings.Trim(value, `"`)
		}
	}
	return v, in.Err()
}

func minecraft(file string) string {
	text, err := os.ReadFile(file)
	if err != nil {
		return ""
	}
	var pack struct {
		Components []struct{ UID, Version string }
	}
	_ = json.Unmarshal(text, &pack) // no version is an answer too
	for _, c := range pack.Components {
		if c.UID == "net.minecraft" {
			return c.Version
		}
	}
	return ""
}

func steamLibraries(dir string) []string {
	all := []string{filepath.Join(dir, "steamapps")}
	for _, pair := range vdf(filepath.Join(dir, "steamapps", "libraryfolders.vdf")) {
		if at := filepath.Join(pair[1], "steamapps"); pair[0] == "path" && !slices.Contains(all, at) {
			all = append(all, at)
		}
	}
	return all
}

func steamManifests(dir string) (all []map[string]string) {
	for _, library := range steamLibraries(dir) {
		files, _ := filepath.Glob(filepath.Join(library, "appmanifest_*.acf"))
		for _, file := range files {
			v := map[string]string{}
			for _, pair := range vdf(file) {
				v[pair[0]] = pair[1]
			}
			all = append(all, v)
		}
	}
	return all
}

func steamGames(dir string) (all []game) {
	for _, v := range steamManifests(dir) {
		if strings.HasPrefix(v["name"], "Proton") || strings.HasPrefix(v["name"], "Steam Linux Runtime") || v["appid"] == "228980" {
			continue // tools
		}
		played, _ := strconv.ParseInt(v["LastPlayed"], 10, 64)
		all = append(all, game{kind: "steam", id: v["appid"], name: v["name"], played: played})
	}
	return all
}

func steamSize(dir string) (sum float64) {
	for _, v := range steamManifests(dir) {
		bytes, _ := strconv.ParseFloat(v["SizeOnDisk"], 64)
		sum += bytes
	}
	return sum
}

// vdf gives each "name" "value" line of a file of Steam, without the tree.
func vdf(file string) (all [][2]string) {
	text, _ := os.ReadFile(file)
	for line := range strings.Lines(string(text)) {
		if part := strings.Split(strings.TrimSpace(line), `"`); len(part) == 5 {
			all = append(all, [2]string{part[1], part[3]})
		}
	}
	return all
}

// size is what a folder takes on the disk.
func size(ctx context.Context, dir string) (sum float64) {
	_ = filepath.WalkDir(dir, func(_ string, entry fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			return nil //nolint:nilerr // a folder that is not readable counts as nothing
		}
		if info, err := entry.Info(); err == nil {
			if stat, ok := info.Sys().(*syscall.Stat_t); ok {
				sum += float64(stat.Blocks) * 512
			}
		}
		return nil
	})
	return sum
}
