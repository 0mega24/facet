// Package source brings values to the deck, and takes words from its keys: programs, files, and the built-in sources.
package source

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"time"

	"github.com/pelletier/go-toml/v2"

	"github.com/0mega24/facet/internal/config"
)

// Update is news of one source. It changes the values that it has, and nil takes one away. No Values at all means that
// the source is gone.
type Update struct {
	Source string
	Values map[string]any
}

// Command is what a key says to a source.
type Command struct {
	Words []string
	Done  func(error)
}

// Func runs until the source fails or the context ends.
type Func func(ctx context.Context, emit func(map[string]any), commands <-chan Command) error

// Set is the sources that run.
type Set struct {
	Updates chan Update
	running map[string]*running
	last    context.Context //nolint:containedctx // the life of the program; each source gets its own part of it
}

type running struct {
	def      config.Source
	stop     context.CancelFunc
	ended    chan struct{}
	commands chan Command
}

// NewSet makes an empty set.
func NewSet(ctx context.Context) *Set {
	return &Set{Updates: make(chan Update, 64), running: map[string]*running{}, last: ctx}
}

// Use starts and stops sources until they are those of the config. One that did not change keeps running.
func (s *Set) Use(defs map[string]*config.Source) error {
	next := map[string]Func{}
	for name, def := range defs {
		if def.Off {
			continue
		}
		run, err := open(def)
		if err != nil {
			return fmt.Errorf("source %s: %w", name, err)
		}
		next[name] = run
	}
	for name, r := range s.running {
		if next[name] == nil || !reflect.DeepEqual(r.def, *defs[name]) {
			r.stop()
			delete(s.running, name)
			if next[name] == nil {
				go func() { s.Updates <- Update{Source: name} }()
			}
		}
	}
	for name, run := range next {
		if s.running[name] == nil {
			ctx, stop := context.WithCancel(s.last)
			r := &running{*defs[name], stop, make(chan struct{}), make(chan Command, 16)}
			s.running[name] = r
			go s.keep(ctx, name, run, r)
		}
	}
	return nil
}

// Wait waits until all sources have ended, after the end of their context.
func (s *Set) Wait() {
	for _, r := range s.running {
		<-r.ended
	}
}

// Send gives a command to a source.
func (s *Set) Send(name string, c Command) {
	r := s.running[name]
	if r == nil {
		c.Done(fmt.Errorf("the source %s is off", name))
		return
	}
	select {
	case r.commands <- c:
	default:
		c.Done(fmt.Errorf("the source %s is busy", name))
	}
}

// keep starts a source again when it fails.
func (s *Set) keep(ctx context.Context, name string, run Func, r *running) {
	defer close(r.ended)
	send := func(u Update) {
		select {
		case s.Updates <- u:
		case <-ctx.Done():
		}
	}
	const least, most = time.Second, time.Minute
	wait, said := least, ""
	for {
		started := time.Now()
		err := run(ctx, func(values map[string]any) { send(Update{name, values}) }, r.commands)
		if ctx.Err() != nil {
			return
		}
		if err == nil {
			err = errors.New("it ended")
		}
		if err.Error() != said {
			said = err.Error()
			log.Printf("source %s: %v", name, err)
		}
		send(Update{Source: name})
		if time.Since(started) > most {
			wait = least
		}
		for again := time.After(wait); again != nil; {
			select {
			case c := <-r.commands:
				c.Done(fmt.Errorf("source %s: %w", name, err))
			case <-again:
				again = nil
			case <-ctx.Done():
				return
			}
		}
		wait = min(wait*2, most)
	}
}

func open(def *config.Source) (Func, error) {
	switch {
	case def.Run != "":
		return program(def.Run, def.Dir), nil
	case def.File != "":
		return watchFile(Expand(def.File)), nil
	}
	options := options(def.Options)
	switch def.Builtin {
	case "audio":
		return audio, nil
	case "media":
		return media(options), nil
	case "system":
		return system, nil
	case "games":
		return games(options), nil
	case "obs":
		return obs(options), nil
	case "shale":
		return shale, nil
	case "spotify":
		return NewSpotify().follow, nil
	case "vesktop":
		return vesktop, nil
	}
	return nil, fmt.Errorf("there is no built-in source %q", def.Builtin)
}

type options map[string]any

// path is an option that is a path, or its usual place.
func (o options) path(name, usual string) string {
	if text, ok := o[name].(string); ok {
		return Expand(text)
	}
	return Expand(usual)
}

func (o options) list(name string) (all []string) {
	items, _ := o[name].([]any)
	for _, item := range items {
		if text, ok := item.(string); ok {
			all = append(all, text)
		}
	}
	return all
}

// Expand puts the home folder and variables in a path.
func Expand(path string) string {
	if rest, ok := strings.CutPrefix(path, "~/"); ok {
		return filepath.Join(os.Getenv("HOME"), rest)
	}
	return os.ExpandEnv(path)
}

func cacheDir() string {
	dir, err := os.UserCacheDir()
	if err != nil {
		dir = os.TempDir()
	}
	return filepath.Join(dir, "facet")
}

// command is a program whose children end with it.
func command(ctx context.Context, name string, args ...string) *exec.Cmd {
	c := exec.CommandContext(ctx, name, args...)
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	c.Cancel = func() error { return syscall.Kill(-c.Process.Pid, syscall.SIGTERM) }
	c.WaitDelay = 2 * time.Second
	return c
}

// output runs a short program.
func output(ctx context.Context, name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, err := command(ctx, name, args...).Output()
	var exit *exec.ExitError
	if errors.As(err, &exit) && len(exit.Stderr) > 0 {
		return out, fmt.Errorf("%s: %s", name, bytes.TrimSpace(exit.Stderr))
	}
	if err != nil {
		return out, fmt.Errorf("%s: %w", name, err)
	}
	return out, nil
}

// lines runs a program and gives each line of its output. stdin gets what each command says.
func lines(ctx context.Context, c *exec.Cmd, commands <-chan Command, line func([]byte) error) error {
	stdout, err := c.StdoutPipe()
	if err != nil {
		return err
	}
	var stdin io.WriteCloser
	if commands != nil {
		if stdin, err = c.StdinPipe(); err != nil {
			return err
		}
	}
	var complaint tail
	c.Stderr = &complaint
	if err := c.Start(); err != nil {
		return err
	}
	ended := make(chan struct{})
	defer close(ended)
	if commands != nil {
		go func() {
			for {
				select {
				case say := <-commands:
					_, err := io.WriteString(stdin, strings.ReplaceAll(strings.Join(say.Words, " "), "\n", " ")+"\n")
					say.Done(err)
				case <-ended:
					return
				case <-ctx.Done():
					return
				}
			}
		}()
	}
	in := bufio.NewReader(stdout)
	for {
		text, err := in.ReadBytes('\n')
		if text = bytes.TrimSpace(text); len(text) > 0 || err == nil {
			if err := line(text); err != nil {
				_ = c.Cancel()
				_ = c.Wait()
				return err
			}
		}
		if err != nil {
			break
		}
	}
	if err := c.Wait(); err != nil {
		return fmt.Errorf("%w: %s", err, bytes.TrimSpace(complaint))
	}
	return nil
}

// tail keeps the last part of what a program complains about.
type tail []byte

func (t *tail) Write(p []byte) (int, error) {
	*t = append(*t, p...)
	if extra := len(*t) - 300; extra > 0 {
		*t = (*t)[extra:]
	}
	return len(p), nil
}

func program(run, dir string) Func {
	return func(ctx context.Context, emit func(map[string]any), commands <-chan Command) error {
		c := command(ctx, "sh", "-c", run)
		c.Dir = dir
		return lines(ctx, c, commands, func(line []byte) error {
			if len(line) == 0 {
				return nil
			}
			var values map[string]any
			if err := json.Unmarshal(line, &values); err != nil {
				return fmt.Errorf("a line that is no JSON object: %.80q", line)
			}
			if values != nil {
				emit(values)
			}
			return nil
		})
	}
}

// watchFile gives the values of a file each time that it changes.
func watchFile(path string) Func {
	return func(ctx context.Context, emit func(map[string]any), commands <-chan Command) error {
		var seen os.FileInfo
		before := map[string]any{}
		tick := time.NewTicker(time.Second / 4)
		defer tick.Stop()
		for {
			info, err := os.Stat(path)
			if err != nil {
				return err
			}
			if seen == nil || !info.ModTime().Equal(seen.ModTime()) || info.Size() != seen.Size() || !os.SameFile(info, seen) {
				values, err := readFile(path)
				if err == nil { // a file that is half written is read again
					seen = info
					next := map[string]any{}
					for name := range before {
						next[name] = nil
					}
					maps.Copy(next, values)
					before = values
					emit(next)
				} else if time.Since(info.ModTime()) > 5*time.Second {
					return err
				}
			}
			select {
			case <-tick.C:
			case c := <-commands:
				c.Done(errors.New("a file takes no words"))
			case <-ctx.Done():
				return nil
			}
		}
	}
}

func readFile(path string) (map[string]any, error) {
	text, err := os.ReadFile(path) //nolint:gosec // the user names the file, or it is in their own runtime folder
	if err != nil {
		return nil, err
	}
	var values map[string]any
	if strings.HasSuffix(path, ".toml") {
		err = toml.Unmarshal(text, &values)
	} else {
		err = json.Unmarshal(text, &values)
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return values, nil
}
