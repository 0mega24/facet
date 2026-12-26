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
	"strconv"
	"strings"
	"time"
)

// media follows the players through playerctl. It gives app, title, artist, playing, shuffle, position, length (both in
// seconds) and cover (the path of a picture), and nothing while no player runs.
func media(ctx context.Context, emit func(map[string]any), commands <-chan Command) error {
	go refuse(ctx, commands)
	const field = "\x1f"
	form := strings.Join([]string{
		"{{status}}", "{{position}}", "{{mpris:length}}", "{{shuffle}}", "{{playerName}}", "{{mpris:artUrl}}",
		"{{title}}", "{{artist}}",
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
	c := command(ctx, "playerctl", "--follow", "metadata", "--format", form)
	return lines(ctx, c, nil, func(line []byte) error {
		f := strings.Split(string(line), field)
		if len(f) != 8 {
			gone := map[string]any{}
			for _, name := range []string{"app", "title", "artist", "playing", "shuffle", "position", "length", "cover"} {
				gone[name] = nil
			}
			shown = ""
			emit(gone)
			return nil
		}
		seconds := func(text string) float64 { v, _ := strconv.ParseFloat(text, 64); return v / 1e6 }
		emit(map[string]any{
			"playing": f[0] == "Playing", "position": seconds(f[1]), "length": seconds(f[2]), "shuffle": f[3] == "true",
			"app": f[4], "title": f[6], "artist": f[7],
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
	})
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
	return path, os.WriteFile(path, data, 0o600)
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
