package source

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// tester runs a source and keeps its values.
type tester struct {
	*testing.T
	commands chan Command

	mu     sync.Mutex
	values map[string]any
}

func runSource(t *testing.T, run Func) *tester {
	t.Helper()
	s := &tester{T: t, commands: make(chan Command, 1), values: map[string]any{}}
	ctx, stop := context.WithCancel(context.Background())
	ended := make(chan error, 1)
	go func() {
		ended <- run(ctx, func(values map[string]any) {
			s.mu.Lock()
			defer s.mu.Unlock()
			maps.Copy(s.values, values)
		}, s.commands)
	}()
	t.Cleanup(func() {
		stop()
		if err := <-ended; err != nil {
			t.Logf("the source ended: %v", err)
		}
	})
	return s
}

func (s *tester) want(name string, want any) {
	s.Helper()
	var got any
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		s.mu.Lock()
		got = s.values[name]
		s.mu.Unlock()
		if reflect.DeepEqual(got, want) {
			return
		}
	}
	s.Errorf("%s = %#v, want %#v", name, got, want)
}

func (s *tester) say(words ...string) error {
	done := make(chan error, 1)
	s.commands <- Command{Words: words, Done: func(err error) { done <- err }}
	return <-done
}

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestGames(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", filepath.Join(dir, "cache"))
	modrinth := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/project/pack1/version" {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, `[
			{"id": "v4", "version_number": "3.1-beta", "version_type": "beta", "date_published": "2026-04-01T00:00:00Z", "game_versions": ["26.3"]},
			{"id": "v3", "version_number": "3.0", "version_type": "release", "date_published": "2026-03-01T00:00:00Z", "game_versions": ["26.3"]},
			{"id": "v2", "version_number": "2.0", "version_type": "release", "date_published": "2026-02-01T00:00:00Z", "game_versions": ["26.1"]},
			{"id": "v1", "version_number": "1.0", "version_type": "release", "date_published": "2026-01-01T00:00:00Z", "game_versions": ["26.1"]}]`)
	}))
	defer modrinth.Close()
	prism, steam := filepath.Join(dir, "prism"), filepath.Join(dir, "steam")
	write(t, prism+"/instances/a/instance.cfg", "[General]\nname=Old\nlastLaunchTime=1000000\n")
	write(t, prism+"/instances/b/instance.cfg", "[General]\nname=Pack\nlastLaunchTime=3000000\nManagedPackType=modrinth\nManagedPackID=pack1\nManagedPackVersionID=v1\n")
	write(t, prism+"/instances/b/mmc-pack.json", `{"components": [{"uid": "net.minecraft", "version": "26.1"}]}`)
	write(t, prism+"/instances/c/instance.cfg", "name=Never\nlastLaunchTime=0\n")
	write(t, steam+"/steamapps/libraryfolders.vdf", "\"libraryfolders\"\n{\n\t\"0\"\n\t{\n\t\t\"path\"\t\t\""+dir+"/more\"\n\t}\n}\n")
	write(t, dir+"/more/steamapps/appmanifest_620.acf", "\"AppState\"\n{\n\t\"appid\"\t\t\"620\"\n\t\"name\"\t\t\"Portal 2\"\n\t\"LastPlayed\"\t\t\"2000\"\n\t\"SizeOnDisk\"\t\t\"12000000000\"\n}\n")

	s := runSource(t, games(options{"prism": prism, "steam": steam, "modrinth": modrinth.URL, "pin": []any{"Old"}}))
	item := func(kind, id, name string, played int64) any {
		return map[string]any{"kind": kind, "id": id, "name": name, "played": played}
	}
	s.want("recent", []any{item("prism", "a", "Old", 1000), item("prism", "b", "Pack", 3000), item("steam", "620", "Portal 2", 2000)})
	s.want("steam_size", 12e9)
	s.want("updates", []any{map[string]any{"id": "b", "name": "Pack", "have": "1.0", "version": "3.0", "minecraft": "26.3"}})
	if err := s.say("skip", "b"); err != nil {
		t.Error(err)
	}
	s.want("updates", []any{})
}

// serveUnix answers each line at a socket.
func serveUnix(t *testing.T, path string, answer func(conn net.Conn, line string)) {
	t.Helper()
	l, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				for in := bufio.NewScanner(conn); in.Scan(); {
					answer(conn, in.Text())
				}
			}()
		}
	}()
}

func TestShale(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s")
	t.Setenv("SHALE_STREAM", path)
	done := make(chan string, 10)
	serveUnix(t, path, func(conn net.Conn, line string) {
		if line != `{"type":"watch"}` {
			done <- line
			return
		}
		fmt.Fprintln(conn, `{"type":"hello"}`)
		fmt.Fprintln(conn, `{"type":"full","monitors":{"1":{"awake":true}},"focus":{"window":7},"session":{"locked":false},"windows":{"7":{"app_id":"krita","title":"a"},"9":{"app_id":"zed"},"8":{"app_id":"zed","recording":true}}}`)
		fmt.Fprintln(conn, `{"type":"patch","focus":{"window":8},"windows":{"7":null}}`)
		fmt.Fprintln(conn, `{"type":"patch","session":{"locked":true},"monitors":{"1":{"awake":false}}}`)
	})
	s := runSource(t, shale)
	s.want("app", "zed")
	s.want("recording", true)
	s.want("locked", true)
	s.want("awake", false)
	if err := s.say("app", "ze*", "false"); err != nil {
		t.Error(err)
	}
	if got, want := <-done, `{"args":["node","9","-f"],"type":"do"}`; got != want { // the next one, after 8
		t.Errorf("shale hears %s, want %s", got, want)
	}
	mark := filepath.Join(t.TempDir(), "started")
	if err := s.say("app", "krita", "touch "+mark); err != nil { // its window is gone
		t.Error(err)
	}
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if _, err := os.Stat(mark); err == nil {
			break
		} else if time.Now().After(end) {
			t.Fatal("the app without a window did not start")
		}
	}
}

func TestVesktop(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", dir)
	heard := make(chan string, 1)
	serveUnix(t, filepath.Join(dir, "vesktop.sock"), func(conn net.Conn, line string) {
		time.Sleep(50 * time.Millisecond)
		answer := "ok\n"
		if line == "run-shortcut nope" {
			answer = "error: invalid shortcut\n"
		}
		if _, err := io.WriteString(conn, answer); err != nil {
			t.Errorf("nobody is there for the answer, and the real Vesktop crashes: %v", err)
		}
		heard <- line
	})
	s := runSource(t, vesktop)
	s.want("running", true)
	if err := s.say("toggleCamera"); err != nil {
		t.Error(err)
	}
	if got := <-heard; got != "run-shortcut toggleCamera" {
		t.Errorf("Vesktop hears %q", got)
	}
	if err := s.say("nope"); err == nil {
		t.Error("a refused shortcut is no error")
	}
	<-heard

	// The plugin tells of a call. It is gone with the call, and with the process that wrote it.
	call := filepath.Join(dir, "facet-discord.json")
	write(t, call, fmt.Sprintf(`{"pid": %d, "channel": "General", "muted": true}`, os.Getpid()))
	s.want("channel", "General")
	s.want("muted", true)
	write(t, call, fmt.Sprintf(`{"pid": %d, "mentions": 2}`, os.Getpid()))
	s.want("channel", nil)
	s.want("mentions", 2.0)
	write(t, call, `{"pid": 4194305, "channel": "General", "mentions": 3}`)
	s.want("mentions", nil)
	s.want("channel", nil)
}

// TestSpotify logs in, likes a song and takes it back, with a new refresh token each time as Spotify gives them.
func TestSpotify(t *testing.T) {
	dir := t.TempDir()
	var mu sync.Mutex
	const song = "spotify:track:4uLU6hMCjMI75M1A2tKUQC"
	likes, tokens := map[string]bool{}, 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		uri := r.URL.Query().Get("uris")
		switch {
		case r.URL.Path == "/api/token":
			code, old := r.PostFormValue("code"), r.PostFormValue("refresh_token")
			if r.PostFormValue("client_id") != "me" || code != "yes" && old != fmt.Sprintf("refresh%d", tokens) {
				http.Error(w, `{"error": "invalid_grant"}`, http.StatusBadRequest)
				return
			}
			tokens++
			fmt.Fprintf(w, `{"access_token": "access%d", "expires_in": 3600, "refresh_token": "refresh%d"}`, tokens, tokens)
		case r.Header.Get("Authorization") != fmt.Sprintf("Bearer access%d", tokens):
			http.Error(w, "who are you", http.StatusUnauthorized)
		case r.URL.Path == "/me/library/contains":
			fmt.Fprintf(w, "[%t]", likes[uri])
		case r.URL.Path == "/me/library" && r.Method == http.MethodPut:
			likes[uri] = true
		case r.URL.Path == "/me/library" && r.Method == http.MethodDelete:
			delete(likes, uri)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	player := filepath.Join(dir, "bin", "playerctl")
	write(t, player, "#!/bin/sh\necho /com/spotify/track/4uLU6hMCjMI75M1A2tKUQC\nwhile [ ! -e "+dir+"/ad ]; do sleep 0.02; done\necho /com/spotify/ad/1\nexec sleep 60\n")
	if err := os.Chmod(player, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", filepath.Dir(player)+":"+os.Getenv("PATH"))
	file := filepath.Join(dir, "state", "spotify.json")
	open := func() *Spotify { return &Spotify{accounts: server.URL, api: server.URL, file: file} }

	s := runSource(t, open().follow)
	if err := s.say("like"); err == nil {
		t.Error("a like without a login is no error")
	}
	err := open().Login(t.Context(), "me", func(address string) {
		u, err := url.Parse(address)
		if err != nil {
			t.Error(err)
			return
		}
		for state, want := range map[string]int{"guess": http.StatusNotFound, u.Query().Get("state"): http.StatusOK} {
			answer, err := http.Get(SpotifyBack + "?code=yes&state=" + state)
			if err != nil {
				t.Error(err)
				return
			}
			_ = answer.Body.Close()
			if answer.StatusCode != want {
				t.Errorf("the way back with the state %q gives %s", state, answer.Status)
			}
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(file); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("the login is in %v, %v", info, err)
	}
	for _, step := range []struct {
		say  string
		want bool
	}{{"check", false}, {"like", true}, {"like", false}, {"like", true}} {
		if err := s.say(step.say); err != nil {
			t.Error(err)
		}
		s.want("liked", step.want)
		mu.Lock()
		if likes[song] != step.want {
			t.Errorf("after %q Spotify has %v", step.say, likes)
		}
		mu.Unlock()
	}
	write(t, filepath.Join(dir, "ad"), "")
	s.want("liked", nil)
}

func TestFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.toml")
	write(t, path, "quiet = true\n[a]\nb = 'x'\n")
	s := runSource(t, watchFile(path))
	s.want("a", map[string]any{"b": "x"})
	time.Sleep(10 * time.Millisecond)
	write(t, path, "[a]\nb = 'other'\n")
	s.want("a", map[string]any{"b": "other"})
	s.want("quiet", nil)
}

// TestOBS talks to a server with the messages of the protocol of obs-websocket 5.
func TestOBS(t *testing.T) {
	var mu sync.Mutex
	streaming, scene := false, "Desk"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		up := websocket.Upgrader{Subprotocols: []string{"obswebsocket.json"}}
		conn, err := up.Upgrade(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.Close()
		send := func(op int, d any) { _ = conn.WriteJSON(map[string]any{"op": op, "d": d}) }
		send(0, map[string]any{"obsWebSocketVersion": "5.5.0", "rpcVersion": 1})
		for {
			var in struct {
				Op int
				D  struct {
					RequestType, RequestID string
					RequestData            struct{ SceneName string }
				}
			}
			_, text, err := conn.ReadMessage()
			if err != nil || json.Unmarshal(text, &in) != nil {
				return
			}
			if in.Op == 1 {
				send(2, map[string]any{"negotiatedRpcVersion": 1})
				continue
			}
			mu.Lock()
			var data map[string]any
			switch in.D.RequestType {
			case "GetStreamStatus":
				data = map[string]any{"outputActive": streaming, "outputDuration": 61000, "outputTotalFrames": 200, "outputSkippedFrames": 3}
			case "ToggleStream":
				streaming = !streaming
				data = map[string]any{"outputActive": streaming}
			case "GetSceneList":
				data = map[string]any{"currentProgramSceneName": scene, "scenes": []any{map[string]any{"sceneName": "Full Game"}, map[string]any{"sceneName": "Desk"}}}
			case "SetCurrentProgramScene":
				scene = in.D.RequestData.SceneName
			case "GetStats":
				data = map[string]any{"cpuUsage": 8.4}
			case "GetRecordStatus":
				data = map[string]any{"outputActive": false}
			}
			mu.Unlock()
			send(7, map[string]any{
				"requestType": in.D.RequestType, "requestId": in.D.RequestID,
				"requestStatus": map[string]any{"result": true, "code": 100}, "responseData": data,
			})
		}
	}))
	defer server.Close()
	config := filepath.Join(t.TempDir(), "config.json")
	write(t, config, `{"server_port": 1, "server_password": ""}`)
	s := runSource(t, obs(options{"config": config, "address": strings.TrimPrefix(server.URL, "http://")}))
	s.want("streaming", false)
	s.want("lost", 1.5)
	s.want("scene", "Desk")
	if err := s.say("stream"); err != nil {
		t.Error(err)
	}
	s.want("streaming", true)
	if err := s.say("scene", "Full", "Game"); err != nil {
		t.Error(err)
	}
	s.want("scene", "Full Game")
	s.want("scenes", []any{map[string]any{"name": "Desk", "shown": false}, map[string]any{"name": "Full Game", "shown": true}})
}

func TestSpectrum(t *testing.T) {
	var s spectrum
	hear := func(tone float64) (bars [4]float64, heard bool) {
		for range 20 {
			var sound [hearWindow]float64
			for i := range sound {
				sound[i] = .1 * math.Sin(2*math.Pi*tone*float64(i)/hearRate)
			}
			bars, heard = s.next(&sound)
		}
		return bars, heard
	}
	for band, tone := range []float64{90, 300, 1000, 3000} {
		if bars, heard := hear(tone); !heard || bars[band] < .9 {
			t.Errorf("a tone of %v Hz gives %v, want bar %d", tone, bars, band)
		}
	}
	if bars, _ := hear(90); bars[1] > .1 || bars[2] > .1 || bars[3] > .1 {
		t.Errorf("a low tone gives %v, want only the first bar", bars)
	}
	if bars, heard := hear(0); heard || bars[0] > .1 {
		t.Errorf("silence gives %v", bars)
	}
}
