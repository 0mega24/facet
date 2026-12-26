package source

import (
	"context"
	"errors"
	"net"
	"os"
	"strings"
	"time"
)

// vesktop reaches the shortcuts of Vesktop. It gives running, and takes the name of a shortcut, such as toggleCamera or
// disconnectFromVoiceChannel. Vesktop tells no state back.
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
		_, err = conn.Write([]byte("run-shortcut " + text + "\n"))
		return err
	}
	tick := time.NewTicker(3 * time.Second)
	defer tick.Stop()
	was := false
	for first := true; ; first = false {
		if is := say("") == nil; is != was || first {
			was = is
			emit(map[string]any{"running": is})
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
