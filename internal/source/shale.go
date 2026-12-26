package source

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"os"
	"os/exec"
	"path"
	"slices"
	"strconv"
	"strings"
	"syscall"
)

type window struct {
	ID         int
	App        string `json:"app_id"`
	Title      string
	Private    bool
	Recording  bool
	Fullscreen bool
}

// screen is the part of shale's event stream that the deck shows.
type screen struct {
	Windows  map[string]*window
	Monitors map[string]*struct{ Awake bool }
	Focus    struct{ Window *int }
	Session  struct{ Locked bool }
}

// shale follows the compositor of that name. It gives app, title, private, fullscreen, recording, locked and awake. It
// takes "app ID COMMAND": go to the next window of an app, or start it.
func shale(ctx context.Context, emit func(map[string]any), commands <-chan Command) error {
	address := cmp.Or(os.Getenv("SHALE_STREAM"), os.Getenv("XDG_RUNTIME_DIR")+"/shale-stream")
	var dial net.Dialer
	conn, err := dial.DialContext(ctx, "unix", address)
	if err != nil {
		return err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	if _, err := conn.Write([]byte(`{"type":"watch"}` + "\n")); err != nil {
		return err
	}
	messages, failed := make(chan []byte), make(chan error, 1)
	ended := make(chan struct{})
	defer close(ended)
	go func() {
		for in := bufio.NewReader(conn); ; {
			line, err := in.ReadBytes('\n')
			if err != nil {
				failed <- err
				return
			}
			select {
			case messages <- line:
			case <-ended:
				return
			}
		}
	}()
	var s screen
	for {
		select {
		case line := <-messages:
			changed, err := s.read(line)
			if err != nil {
				return err
			}
			if changed {
				emit(s.values())
			}
		case c := <-commands:
			c.Done(s.do(ctx, c.Words, func(args ...string) error {
				say, err := json.Marshal(map[string]any{"type": "do", "args": args})
				if err != nil {
					return err
				}
				_, err = conn.Write(append(say, '\n'))
				return err
			}))
		case err := <-failed:
			return err
		}
	}
}

func (s *screen) read(line []byte) (bool, error) {
	var message struct{ Type string }
	if err := json.Unmarshal(line, &message); err != nil {
		return false, err
	}
	switch message.Type {
	case "full":
		*s = screen{}
	case "patch": // whole objects, and null for one that is gone
	default:
		return false, nil
	}
	if err := json.Unmarshal(line, s); err != nil {
		return false, err
	}
	maps.DeleteFunc(s.Windows, func(_ string, w *window) bool { return w == nil })
	return true, nil
}

func (s *screen) values() map[string]any {
	v := map[string]any{"locked": s.Session.Locked, "app": "", "title": "", "private": false, "fullscreen": false, "recording": false, "awake": len(s.Monitors) == 0}
	for _, m := range s.Monitors {
		if m != nil && m.Awake {
			v["awake"] = true
		}
	}
	for _, w := range s.Windows {
		if w.Recording {
			v["recording"] = true
		}
	}
	if w := s.focused(); w != nil {
		v["app"], v["title"], v["private"], v["fullscreen"] = w.App, w.Title, w.Private, w.Fullscreen
	}
	return v
}

func (s *screen) focused() *window {
	if s.Focus.Window == nil {
		return nil
	}
	return s.Windows[strconv.Itoa(*s.Focus.Window)]
}

func (s *screen) do(ctx context.Context, words []string, shalec func(args ...string) error) error {
	if len(words) < 2 || words[0] != "app" {
		return errors.New(`shale takes "app <id> <command>"`)
	}
	var all []int
	for id, w := range s.Windows {
		if ok, _ := path.Match(strings.ToLower(words[1]), strings.ToLower(w.App)); ok {
			if n, err := strconv.Atoi(id); err == nil {
				all = append(all, n)
			}
		}
	}
	if len(all) == 0 {
		if len(words) < 3 {
			return fmt.Errorf("%s has no window", words[1])
		}
		return Spawn(ctx, strings.Join(words[2:], " "))
	}
	slices.Sort(all)
	next := all[0]
	if w := s.focused(); w != nil {
		if at := slices.Index(all, *s.Focus.Window); at >= 0 {
			next = all[(at+1)%len(all)]
		}
	}
	return shalec("node", strconv.Itoa(next), "-f")
}

// Spawn starts a program that stays when facet ends.
func Spawn(ctx context.Context, run string) error {
	c := exec.CommandContext(context.WithoutCancel(ctx), "sh", "-c", run)
	c.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := c.Start(); err != nil {
		return err
	}
	go func() { _ = c.Wait() }()
	return nil
}
