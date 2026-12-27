package source

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// SpotifyBack is the address that the app in Spotify's dashboard must allow.
const SpotifyBack = "http://127.0.0.1:8473/callback"

// Spotify is the web API with the login of one person: the usual controls of a player have no like.
type Spotify struct {
	accounts, api, file string

	access string
	until  time.Time // the end of access
	wait   time.Time // Spotify wants no question before it
}

type spotifyLogin struct {
	Client  string `json:"client_id"`
	Refresh string `json:"refresh_token"`
}

// NewSpotify uses the login that Login has kept.
func NewSpotify() *Spotify {
	state := cmp.Or(os.Getenv("XDG_STATE_HOME"), os.Getenv("HOME")+"/.local/state")
	return &Spotify{
		accounts: "https://accounts.spotify.com", api: "https://api.spotify.com/v1",
		file: filepath.Join(state, "facet", "spotify.json"),
	}
}

// follow gives liked for the song of the Spotify app, and ready when that is known. It takes "like", which also takes a
// like back, and "check", which asks again.
func (s *Spotify) follow(ctx context.Context, emit func(map[string]any), commands <-chan Command) error {
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	songs := make(chan string)
	failed := make(chan error, 1)
	go func() {
		c := command(ctx, "playerctl", "--player=spotify", "--follow", "metadata", "--format", "{{mpris:trackid}}")
		failed <- lines(ctx, c, nil, func(line []byte) error {
			select {
			case songs <- spotifyURI(string(line)):
			case <-ctx.Done():
			}
			return nil
		})
	}()
	song := ""
	var liked any
	show := func(now any) {
		liked = now
		emit(map[string]any{"liked": liked, "ready": liked != nil})
	}
	check := func() error {
		if song == "" {
			show(nil)
			return nil
		}
		var has []bool
		err := s.call(ctx, http.MethodGet, "/me/library/contains", song, &has)
		if err == nil && len(has) != 1 {
			err = errors.New("spotify gives no answer about the song")
		}
		if err != nil {
			show(nil)
			return err
		}
		show(has[0])
		return nil
	}
	said := ""
	for {
		select {
		case next := <-songs:
			if next == song {
				continue
			}
			song = next
			if err := check(); err != nil && !errors.Is(err, os.ErrNotExist) && err.Error() != said {
				said = err.Error()
				log.Printf("source spotify: %v", err)
			}
		case c := <-commands:
			switch {
			case slices.Equal(c.Words, []string{"check"}):
				c.Done(check())
			case !slices.Equal(c.Words, []string{"like"}):
				c.Done(errors.New("spotify knows only like and check"))
			case liked == nil:
				c.Done(errors.New("there is no song to like"))
			default:
				method := http.MethodPut
				if liked == true {
					method = http.MethodDelete
				}
				err := s.call(ctx, method, "/me/library", song, nil)
				if err == nil {
					show(liked != true)
				}
				c.Done(err)
			}
		case err := <-failed:
			return cmp.Or(err, errors.New("playerctl ended"))
		case <-ctx.Done():
			return nil
		}
	}
}

// spotifyURI is the name of a song or an episode in the web API. Advertisements and own files have none.
func spotifyURI(track string) string {
	parts := strings.Split(strings.TrimPrefix(track, "/com/"), "/")
	if len(parts) != 3 || parts[0] != "spotify" || parts[1] != "track" && parts[1] != "episode" {
		return ""
	}
	return strings.Join(parts, ":")
}

func (s *Spotify) call(ctx context.Context, method, path, uri string, answer any) error {
	if time.Now().Before(s.wait) {
		return fmt.Errorf("spotify wants no question before %s", s.wait.Format("15:04"))
	}
	if err := s.renew(ctx); err != nil {
		return err
	}
	return s.ask(ctx, method, s.api+path+"?uris="+url.QueryEscape(uri), nil, answer)
}

// renew gets the next access from the kept login.
func (s *Spotify) renew(ctx context.Context) error {
	if time.Now().Before(s.until) {
		return nil
	}
	text, err := os.ReadFile(s.file)
	if err != nil {
		return err
	}
	var login spotifyLogin
	if err := json.Unmarshal(text, &login); err != nil {
		return fmt.Errorf("%s: %w", s.file, err)
	}
	return s.enter(ctx, &login, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {login.Refresh}})
}

// enter trades a code or a refresh token for access. Spotify may give a new refresh token, and the old one ends then.
func (s *Spotify) enter(ctx context.Context, login *spotifyLogin, form url.Values) error {
	form.Set("client_id", login.Client)
	var answer struct {
		Access  string `json:"access_token"`
		Refresh string `json:"refresh_token"`
		Seconds int    `json:"expires_in"`
	}
	s.access = ""
	if err := s.ask(ctx, http.MethodPost, s.accounts+"/api/token", form, &answer); err != nil {
		return fmt.Errorf("log in again with facet spotify: %w", err)
	}
	s.access, s.until = answer.Access, time.Now().Add(time.Duration(answer.Seconds-60)*time.Second)
	if answer.Refresh == "" || answer.Refresh == login.Refresh {
		return nil
	}
	login.Refresh = answer.Refresh
	text, err := json.Marshal(login) //nolint:gosec // it goes to a file that only this person can open
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.file), 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(s.file+".new", text, 0o600); err != nil {
		return err
	}
	return os.Rename(s.file+".new", s.file)
}

func (s *Spotify) ask(ctx context.Context, method, address string, form url.Values, answer any) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	r, err := http.NewRequestWithContext(ctx, method, address, strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	if form != nil {
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	} else {
		r.Header.Set("Authorization", "Bearer "+s.access)
	}
	got, err := http.DefaultClient.Do(r)
	if err != nil {
		return err
	}
	defer got.Body.Close()
	switch got.StatusCode {
	case http.StatusTooManyRequests:
		seconds, _ := strconv.Atoi(got.Header.Get("Retry-After"))
		s.wait = time.Now().Add(time.Duration(max(seconds, 30)) * time.Second)
	case http.StatusUnauthorized:
		s.until = time.Time{}
	}
	if got.StatusCode >= 300 {
		text, _ := io.ReadAll(io.LimitReader(got.Body, 200))
		return fmt.Errorf("spotify says %s: %s", got.Status, strings.Join(strings.Fields(string(text)), " "))
	}
	if answer == nil {
		return nil
	}
	return json.NewDecoder(got.Body).Decode(answer)
}

// Login lets a person give facet their likes, in a browser that show opens, and keeps the login.
func (s *Spotify) Login(ctx context.Context, client string, show func(address string)) error {
	back, err := url.Parse(SpotifyBack)
	if err != nil {
		return err
	}
	l, err := new(net.ListenConfig).Listen(ctx, "tcp", back.Host)
	if err != nil {
		return err
	}
	verifier, state := rand.Text()+rand.Text(), rand.Text()
	sum := sha256.Sum256([]byte(verifier))
	ended := make(chan error, 1)
	server := &http.Server{ReadHeaderTimeout: 5 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if r.URL.Path != back.Path || q.Get("state") != state { // another page may guess the address
			http.NotFound(w, r)
			return
		}
		err := errors.New("spotify says " + q.Get("error"))
		if code := q.Get("code"); code != "" {
			err = s.enter(r.Context(), &spotifyLogin{Client: client}, url.Values{
				"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {SpotifyBack}, "code_verifier": {verifier},
			})
		}
		if err == nil {
			_, _ = io.WriteString(w, "The deck knows your likes now. You can close this page.")
		} else {
			http.Error(w, "That did not work. The terminal says why.", http.StatusBadGateway)
		}
		select {
		case ended <- err:
		default:
		}
	})}
	go func() { _ = server.Serve(l) }()
	defer func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
		defer cancel()
		_ = server.Shutdown(ctx)
	}()
	show(s.accounts + "/authorize?" + url.Values{
		"client_id": {client}, "response_type": {"code"}, "redirect_uri": {SpotifyBack}, "state": {state},
		"scope": {"user-library-read user-library-modify"}, "code_challenge_method": {"S256"},
		"code_challenge": {base64.RawURLEncoding.EncodeToString(sum[:])},
	}.Encode())
	select {
	case err := <-ended:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}
