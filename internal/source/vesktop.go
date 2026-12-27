package source

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"maps"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"time"
)

// vesktop reaches the shortcuts of Vesktop. It gives running, and takes the name of a shortcut, such as toggleCamera or
// disconnectFromVoiceChannel. With the plugin in vencord/ it also gives the call: channel, since, count, people (name,
// speaking, muted), muted, deafened, camera, sharing; and caller and mentions.
func vesktop(ctx context.Context, emit func(map[string]any), commands <-chan Command) error {
	address := os.Getenv("XDG_RUNTIME_DIR") + "/vesktop.sock"
	say := func(text string) error {
		conn, err := net.DialTimeout("unix", address, time.Second)
		if err != nil {
			return err
		}
		defer conn.Close()
		if text == "" {
			return nil
		}
		if err := conn.SetDeadline(time.Now().Add(10 * time.Second)); err != nil {
			return err
		}
		if _, err := conn.Write([]byte("run-shortcut " + text + "\n")); err != nil {
			return err
		}
		// Vesktop crashes when nobody is there for its answer.
		answer, err := bufio.NewReader(conn).ReadString('\n')
		if err != nil {
			return fmt.Errorf("vesktop gives no answer: %w", err)
		}
		if answer = strings.TrimSpace(answer); answer != "ok" {
			return fmt.Errorf("vesktop says %q", answer)
		}
		return nil
	}
	tick := time.NewTicker(time.Second / 4)
	defer tick.Stop()
	call := filepath.Join(filepath.Dir(address), "facet-discord.json")
	before := map[string]any{}
	running := false
	for n := 0; ; n++ {
		if n%12 == 0 {
			running = say("") == nil
		}
		next := map[string]any{"running": running}
		if running {
			maps.Copy(next, readCall(call))
		}
		if !reflect.DeepEqual(next, before) {
			change := maps.Clone(next)
			for name := range before {
				if _, ok := next[name]; !ok {
					change[name] = nil
				}
			}
			before = next
			emit(change)
		}
		select {
		case <-tick.C:
		case c := <-commands:
			if len(c.Words) != 1 || strings.ContainsAny(c.Words[0], "\r\n") {
				c.Done(errors.New("vesktop takes the name of one shortcut"))
				continue
			}
			c.Done(say(c.Words[0]))
		case <-ctx.Done():
			return nil
		}
	}
}

// readCall gives what the plugin wrote, or nothing when the Discord that wrote it is gone.
func readCall(path string) map[string]any {
	values, err := readFile(path)
	if err != nil {
		return nil
	}
	pid, _ := values["pid"].(float64)
	if pid < 1 || syscall.Kill(int(pid), 0) != nil {
		return nil
	}
	delete(values, "pid")
	return values
}
