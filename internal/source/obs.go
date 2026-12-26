package source

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/andreykaipov/goobs"
	"github.com/andreykaipov/goobs/api/requests/scenes"
)

// obs talks to the websocket server of OBS (Tools, WebSocket Server Settings). It gives streaming, stream_for,
// recording, record_for (seconds), replay, scene, lost and encoder (percent). It takes "stream", "record", "replay" (the
// replay buffer on or off), "clip" and "scene NAME".
//
// Options: config (the file of OBS with the port and the password), address.
func obs(o options) Func {
	return func(ctx context.Context, emit func(map[string]any), commands <-chan Command) error {
		var server struct {
			Port     int    `json:"server_port"`
			Password string `json:"server_password"`
		}
		file := o.path("config", "~/.config/obs-studio/plugin_config/obs-websocket/config.json")
		text, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		if err := json.Unmarshal(text, &server); err != nil {
			return fmt.Errorf("%s: %w", file, err)
		}
		address := net.JoinHostPort("127.0.0.1", strconv.Itoa(server.Port))
		if other, ok := o["address"].(string); ok {
			address = other
		}
		if err := listens(ctx, address, commands); err != nil {
			return err
		}
		client, err := goobs.New(address, goobs.WithPassword(server.Password))
		if err != nil {
			return err
		}
		defer client.Disconnect() //nolint:errcheck // OBS may be gone already
		tick := time.NewTicker(time.Second)
		defer tick.Stop()
		for {
			values, err := obsValues(client)
			if err != nil {
				return err
			}
			emit(values)
			select {
			case <-tick.C:
			case c := <-commands:
				c.Done(obsDo(client, c.Words))
				time.Sleep(50 * time.Millisecond) // OBS answers before it changes
			case <-ctx.Done():
				return nil
			}
		}
	}
}

// listens waits until OBS runs. That is no fault of the source: those are tried again less and less often.
func listens(ctx context.Context, address string, commands <-chan Command) error {
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	for {
		conn, err := (&net.Dialer{Timeout: time.Second}).DialContext(ctx, "tcp", address)
		if err == nil {
			return conn.Close()
		}
		select {
		case <-tick.C:
		case c := <-commands:
			c.Done(errors.New("OBS does not run, or its websocket is off"))
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func obsValues(client *goobs.Client) (map[string]any, error) {
	stream, err := client.Stream.GetStreamStatus()
	if err != nil {
		return nil, err
	}
	record, err := client.Record.GetRecordStatus()
	if err != nil {
		return nil, err
	}
	scene, err := client.Scenes.GetSceneList()
	if err != nil {
		return nil, err
	}
	stats, err := client.General.GetStats()
	if err != nil {
		return nil, err
	}
	replay := false
	if r, err := client.Outputs.GetReplayBufferStatus(); err == nil { // an error when it is not set up
		replay = r.OutputActive
	}
	lost := 0.0
	if stream.OutputTotalFrames > 0 {
		lost = 100 * stream.OutputSkippedFrames / stream.OutputTotalFrames
	}
	all := []any{}
	for _, one := range slices.Backward(scene.Scenes) { // OBS gives the last one first
		all = append(all, map[string]any{"name": one.SceneName, "shown": one.SceneName == scene.CurrentProgramSceneName})
	}
	return map[string]any{
		"scenes": all, "streaming": stream.OutputActive, "stream_for": stream.OutputDuration / 1000, "lost": lost,
		"recording": record.OutputActive, "record_for": record.OutputDuration / 1000,
		"scene": scene.CurrentProgramSceneName, "replay": replay, "encoder": stats.CpuUsage,
	}, nil
}

func obsDo(client *goobs.Client, words []string) error {
	var err error
	switch text := strings.Join(words, " "); {
	case text == "stream":
		_, err = client.Stream.ToggleStream()
	case text == "record":
		_, err = client.Record.ToggleRecord()
	case text == "replay":
		_, err = client.Outputs.ToggleReplayBuffer()
	case text == "clip":
		_, err = client.Outputs.SaveReplayBuffer()
	case strings.HasPrefix(text, "scene "):
		_, err = client.Scenes.SetCurrentProgramScene(scenes.NewSetCurrentProgramSceneParams().WithSceneName(text[6:]))
	default:
		err = fmt.Errorf("obs does not know %q", text)
	}
	return err
}
