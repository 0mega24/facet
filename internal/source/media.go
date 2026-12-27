package source

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// media follows the players through playerctl, or only the option player, or all but the option ignore. It gives player
// (for playerctl), app, name and icon, title, artist, link (or the title and artist without a web page), playing, shuffle,
// position, length (both in seconds) and cover (the path of a picture), and nothing while no player runs.
func media(o options) Func {
	args := []string{}
	for _, name := range []string{"player", "ignore"} {
		if text, ok := o[name].(string); ok {
			args = append(args, map[string]string{"player": "--player=", "ignore": "--ignore-player="}[name]+text)
		}
	}
	return func(ctx context.Context, emit func(map[string]any), commands <-chan Command) error {
		go refuse(ctx, commands)
		return players(ctx, args, emit)
	}
}

func players(ctx context.Context, args []string, emit func(map[string]any)) error {
	const field = "\x1f"
	form := strings.Join([]string{
		"{{status}}", "{{position}}", "{{mpris:length}}", "{{shuffle}}", "{{playerName}}", "{{mpris:artUrl}}",
		"{{title}}", "{{artist}}", "{{playerInstance}}", "{{xesam:url}}",
	}, field)
	covers := make(chan string, 1)
	defer close(covers)
	go func() {
		for address := range covers {
			path, err := cover(ctx, address)
			if err != nil {
				path = ""
			}
			emit(map[string]any{"cover": path})
		}
	}()
	shown := ""
	gone := func() {
		values := map[string]any{}
		for _, name := range []string{
			"player", "app", "name", "icon", "title", "artist", "link", "playing", "shuffle", "position", "length", "cover",
		} {
			values[name] = nil
		}
		shown = ""
		emit(values)
	}
	show := func(line []byte) error {
		f := strings.Split(string(line), field)
		if len(f) != 10 {
			gone()
			return nil
		}
		link := f[9]
		if !strings.HasPrefix(link, "https://") && !strings.HasPrefix(link, "http://") {
			link = strings.TrimSuffix(f[6]+" - "+f[7], " - ")
		}
		seconds := func(text string) float64 { v, _ := strconv.ParseFloat(text, 64); return v / 1e6 }
		emit(map[string]any{
			"playing": f[0] == "Playing", "position": seconds(f[1]), "length": seconds(f[2]), "shuffle": f[3] == "true",
			"app": f[4], "name": title(f[4]), "icon": appIcon(f[4]), "title": f[6], "artist": f[7], "player": f[8], "link": link,
		})
		if f[5] != shown {
			shown = f[5]
			select {
			case <-covers: // only the newest one counts
			default:
			}
			covers <- shown
		}
		return nil
	}
	// playerctl often misses a player that starts, such as VLC with its two names, so it starts again with each new list.
	for ctx.Err() == nil {
		now := playerNames(ctx)
		part, stop := context.WithCancel(ctx)
		changed := false
		watched := make(chan struct{})
		go func() {
			defer close(watched)
			defer stop()
			for part.Err() == nil && !changed {
				select {
				case <-time.After(2 * time.Second):
					changed = playerNames(part) != now && part.Err() == nil
				case <-part.Done():
				}
			}
		}()
		err := lines(part, command(part, "playerctl", slices.Concat(args, []string{"--follow", "metadata", "--format", form})...), nil, show)
		stop()
		<-watched
		if !changed {
			return err
		}
		if _, err := output(ctx, "playerctl", slices.Concat(args, []string{"status"})...); err != nil {
			gone()
		}
	}
	return nil
}

// playerNames is the list of all players, empty without one.
func playerNames(ctx context.Context) string {
	out, _ := output(ctx, "playerctl", "--list-all")
	return string(out)
}

func refuse(ctx context.Context, commands <-chan Command) {
	for {
		select {
		case c := <-commands:
			c.Done(errors.New("this source takes no words"))
		case <-ctx.Done():
			return
		}
	}
}

// cover gives the path of the picture of a song. A web address goes to the cache first.
func cover(ctx context.Context, address string) (string, error) {
	u, err := url.Parse(address)
	if err != nil {
		return "", err
	}
	switch u.Scheme {
	case "file":
		return u.Path, nil
	case "https": // any page in a browser can name an address, so not the plain ones of the own network
	default:
		return "", fmt.Errorf("a cover at %q", address)
	}
	path := filepath.Join(cacheDir(), "covers", fmt.Sprintf("%x", sha256.Sum256([]byte(address))))
	if _, err := os.Stat(path); err == nil {
		return path, nil
	}
	data, err := download(ctx, address, 5<<20)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", err
	}
	old, _ := filepath.Glob(filepath.Join(filepath.Dir(path), "*"))
	if len(old) > 300 {
		for _, f := range old {
			_ = os.Remove(f)
		}
	}
	part, err := os.CreateTemp(filepath.Dir(path), "part") // another source may get the same one now
	if err != nil {
		return "", err
	}
	_, err = part.Write(data)
	if err := errors.Join(err, part.Close()); err != nil {
		return "", err
	}
	return path, os.Rename(part.Name(), path)
}

func download(ctx context.Context, address string, most int64) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("User-Agent", "facet")
	answer, err := http.DefaultClient.Do(request)
	if err != nil {
		return nil, err
	}
	defer answer.Body.Close()
	if answer.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: %s", request.URL.Host, answer.Status)
	}
	data, err := io.ReadAll(io.LimitReader(answer.Body, most+1))
	if int64(len(data)) > most {
		return nil, fmt.Errorf("%s: too large", request.URL.Host)
	}
	return data, err
}
