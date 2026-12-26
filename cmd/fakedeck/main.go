// fakedeck plugs a Stream Deck into the kernel that is not there, for tests. It needs root and the module uhid.
//
// It takes one command per line at a socket and answers each with one line:
//
//	down KEY, up KEY, tap KEY, hold KEY MILLISECONDS, turn DIAL STEPS, push DIAL, save FILE.png, state
package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"image/png"
	"log"
	"net"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/0mega24/facet/internal/fakedeck"
	"github.com/0mega24/facet/internal/hid"
)

func main() {
	log.SetFlags(0)
	model := flag.String("model", "mk2", "mk2, xl or plus")
	socket := flag.String("socket", "/run/fakedeck.sock", "where it takes commands")
	flag.Parse()
	log.Fatalf("fakedeck: %v", run(*model, *socket))
}

// run ends only with a fault.
func run(model, socket string) error {
	m, ok := hid.ModelNamed(model)
	if !ok {
		return fmt.Errorf("there is no model %q", model)
	}
	d := fakedeck.New(&m)
	if err := d.Plug(); err != nil {
		return err
	}
	_ = os.Remove(socket)
	l, err := net.Listen("unix", socket)
	if err != nil {
		return err
	}
	for {
		conn, err := l.Accept()
		if err != nil {
			return err
		}
		for in := bufio.NewScanner(conn); in.Scan(); {
			answer, err := do(d, strings.Fields(in.Text()))
			if err != nil {
				answer = "error: " + err.Error()
			}
			fmt.Fprintln(conn, answer)
		}
		_ = conn.Close()
	}
}

func do(d *fakedeck.Deck, words []string) (string, error) {
	if len(words) == 0 {
		return "", fmt.Errorf("no command")
	}
	n := make([]int, 2)
	for i := range min(len(words)-1, 2) {
		n[i], _ = strconv.Atoi(words[i+1])
	}
	press := func(long time.Duration) error {
		if err := d.Press(n[0], true); err != nil {
			return err
		}
		time.Sleep(long)
		return d.Press(n[0], false)
	}
	switch words[0] {
	case "down":
		return "ok", d.Press(n[0], true)
	case "up":
		return "ok", d.Press(n[0], false)
	case "tap":
		return "ok", press(50 * time.Millisecond)
	case "hold":
		return "ok", press(time.Duration(n[1]) * time.Millisecond)
	case "turn":
		return "ok", d.Turn(n[0], n[1])
	case "push":
		if err := d.PressDial(n[0], true); err != nil {
			return "", err
		}
		return "ok", d.PressDial(n[0], false)
	case "save":
		if len(words) < 2 {
			return "", fmt.Errorf("save needs a file")
		}
		out, err := os.Create(words[1])
		if err != nil {
			return "", err
		}
		defer out.Close()
		return "ok", png.Encode(out, d.Picture())
	case "state":
		text, err := json.Marshal(d.State())
		return string(text), err
	}
	return "", fmt.Errorf("fakedeck does not know %q", words[0])
}
