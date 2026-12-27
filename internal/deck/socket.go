package deck

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"time"

	"github.com/0mega24/facet/internal/config"
)

// Request is one line to the socket.
type Request struct {
	Do   string      `json:"do"`
	Args []string    `json:"args,omitempty"`
	Key  *config.Key `json:"key,omitempty"`
}

// Answer is the line that comes back.
type Answer struct {
	Error  string         `json:"error,omitempty"`
	Values map[string]any `json:"values,omitempty"`
	Page   string         `json:"page,omitempty"`
	Pages  []string       `json:"pages,omitempty"`
	Keys   []Lesson       `json:"keys,omitempty"`
	Kind   string         `json:"kind,omitempty"`
}

// Lesson is a key that can be tried.
type Lesson struct {
	Index int    `json:"index"`
	Label string `json:"label"`
	About string `json:"about"`
	Hold  bool   `json:"hold"` // it does something only when held
	Gray  bool   `json:"gray"`
}

type request struct {
	Request
	answer chan Answer
}

// teacher lights one key and waits for the hand.
type teacher struct {
	lit  bool
	key  int
	kind string
}

func (t *teacher) pressed(key int, kind string) {
	if t.lit && t.key == key {
		t.lit, t.kind = false, kind
	}
}

// Socket is the address of the running program.
func Socket() string {
	dir := os.Getenv("XDG_RUNTIME_DIR")
	if dir == "" {
		dir = filepath.Join(os.TempDir(), fmt.Sprintf("facet-%d", os.Getuid()))
	}
	return filepath.Join(dir, "facet.sock")
}

// Listen answers the commands of other programs.
func (a *App) Listen(ctx context.Context, address string) error {
	if conn, err := net.Dial("unix", address); err == nil {
		_ = conn.Close()
		return fmt.Errorf("facet runs already (%s answers)", address)
	}
	_ = os.Remove(address) // of a program that was killed
	if err := os.MkdirAll(filepath.Dir(address), 0o700); err != nil {
		return err
	}
	l, err := net.Listen("unix", address)
	if err != nil {
		return err
	}
	if err := os.Chmod(address, 0o600); err != nil {
		return errors.Join(err, l.Close())
	}
	context.AfterFunc(ctx, func() { _ = l.Close() })
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			go a.serve(ctx, conn)
		}
	}()
	return nil
}

func (a *App) serve(ctx context.Context, conn net.Conn) {
	defer conn.Close()
	defer context.AfterFunc(ctx, func() { _ = conn.Close() })()
	in, out := bufio.NewScanner(conn), json.NewEncoder(conn)
	for in.Scan() {
		r := request{answer: make(chan Answer, 1)}
		if err := json.Unmarshal(in.Bytes(), &r.Request); err != nil {
			_ = out.Encode(Answer{Error: err.Error()})
			continue
		}
		select {
		case a.requests <- r:
		case <-ctx.Done():
			return
		}
		if out.Encode(<-r.answer) != nil {
			return
		}
	}
}

func (a *App) answer(r *request) Answer {
	if err := a.request(&r.Request); err != nil {
		return Answer{Error: err.Error()}
	}
	switch r.Do {
	case "values":
		text, err := json.Marshal(a.store) // a copy: the store goes on
		if err != nil {
			return Answer{Error: err.Error()}
		}
		var out Answer
		if err := json.Unmarshal(text, &out.Values); err != nil {
			return Answer{Error: err.Error()}
		}
		return out
	case "keys":
		return Answer{Page: a.current(), Keys: a.lessons()}
	case "pages":
		names := a.order()
		rest := []string{}
		for name := range a.cfg.Pages {
			if name != config.Locked && !slices.Contains(names, name) {
				rest = append(rest, name)
			}
		}
		slices.Sort(rest)
		return Answer{Page: a.current(), Pages: append(names, rest...)}
	case "pressed":
		return Answer{Kind: a.teach.kind}
	}
	return Answer{Page: a.current()}
}

func (a *App) request(r *Request) error {
	need := func(n int) error {
		if len(r.Args) < n {
			return fmt.Errorf("%s needs more words", r.Do)
		}
		return nil
	}
	switch r.Do {
	case "values", "keys", "pressed", "pages", "status":
		return nil
	case "page":
		if err := need(1); err != nil {
			return err
		}
		if a.cfg.Pages[r.Args[0]] == nil {
			return fmt.Errorf("there is no page %q", r.Args[0])
		}
		if a.locked() {
			return errors.New("the screen is locked")
		}
		a.show(r.Args[0], true)
	case "do":
		if err := need(1); err != nil {
			return err
		}
		k := config.Key{Press: r.Args[0]}
		if err := a.cfg.Check(&k); err != nil {
			return err
		}
		if a.locked() {
			return errors.New("the screen is locked")
		}
		a.do(-1, k.Press, scope{store: a.store})
	case "put":
		return a.put(r)
	case "drop":
		if err := need(1); err != nil {
			return err
		}
		a.puts = slices.DeleteFunc(a.puts, func(p put) bool { return p.id == r.Args[0] })
	case "light":
		if err := need(1); err != nil {
			return err
		}
		key, err := strconv.Atoi(r.Args[0])
		if err != nil {
			return err
		}
		a.teach = teacher{lit: key >= 0, key: key}
	default:
		return fmt.Errorf("facet does not know %q", r.Do)
	}
	return nil
}

// put shows a guest: args are its name and how long it stays, such as "10m".
func (a *App) put(r *Request) error {
	if len(r.Args) < 1 || r.Key == nil {
		return errors.New("put needs a name and a key")
	}
	if err := a.cfg.Check(r.Key); err != nil {
		return err
	}
	next := put{id: r.Args[0], key: r.Key}
	if len(r.Args) > 1 && r.Args[1] != "" {
		stay, err := time.ParseDuration(r.Args[1])
		if err != nil {
			return err
		}
		next.until = time.Now().Add(stay)
	}
	if i := slices.IndexFunc(a.puts, func(p put) bool { return p.id == next.id }); i >= 0 {
		a.puts[i] = next
		return nil
	}
	a.puts = append(a.puts, next)
	return nil
}

// lessons are the keys that do something now.
func (a *App) lessons() (all []Lesson) {
	for i := range a.places {
		p := &a.places[i]
		if p.Key == nil || p.readout() && p.look.Hold == "" && p.look.Press == "" {
			continue
		}
		v := scope{store: a.store, item: p.item}
		label := config.Fill(p.look.Label, v, nil)
		switch {
		case p.Key.Type == "slider":
			label = fmt.Sprintf("%s, part %d", label, p.Part+1)
		case p.Key.Type == "fader" && p.Up:
			label += ", up"
		case p.Key.Type == "fader":
			label += ", down"
		}
		all = append(all, Lesson{
			Index: i, Label: label, About: config.Fill(p.look.About, v, nil), Gray: p.gray,
			Hold: p.Key.Type != "slider" && p.look.Press == "",
		})
	}
	return all
}

// Ask sends one request to the running program.
func Ask(address string, r *Request) (*Answer, error) {
	conn, err := net.Dial("unix", address)
	if err != nil {
		return nil, fmt.Errorf("facet does not run: %w", err)
	}
	defer conn.Close()
	if err := json.NewEncoder(conn).Encode(r); err != nil {
		return nil, err
	}
	var answer Answer
	if err := json.NewDecoder(conn).Decode(&answer); err != nil {
		return nil, err
	}
	if answer.Error != "" {
		return nil, errors.New(answer.Error)
	}
	return &answer, nil
}
