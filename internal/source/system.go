package source

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// system gives cpu, memory, disk (all in percent), disk_free (bytes), temperature and gpus (name, load, temperature).
func system(ctx context.Context, emit func(map[string]any), commands <-chan Command) error {
	go refuse(ctx, commands)
	var cards sync.WaitGroup
	defer cards.Wait()
	cards.Go(func() { nvidia(ctx, emit) })
	idle, total := cpuTimes()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-tick.C:
		case <-ctx.Done():
			return nil
		}
		v := map[string]any{"memory": memory()}
		nextIdle, nextTotal := cpuTimes()
		if nextTotal > total {
			v["cpu"] = 100 * (1 - (nextIdle-idle)/(nextTotal-total))
		}
		idle, total = nextIdle, nextTotal
		var disk syscall.Statfs_t
		if err := syscall.Statfs(os.Getenv("HOME"), &disk); err == nil && disk.Blocks > 0 {
			used, free := disk.Blocks-disk.Bfree, disk.Bavail
			v["disk"], v["disk_free"] = 100*float64(used)/float64(used+free), float64(free)*float64(disk.Bsize)
		}
		if t, ok := temperature(); ok {
			v["temperature"] = t
		}
		emit(v)
	}
}

func cpuTimes() (idle, total float64) {
	text, _ := os.ReadFile("/proc/stat")
	line, _, _ := strings.Cut(string(text), "\n")
	for i, field := range strings.Fields(line) {
		v, err := strconv.ParseFloat(field, 64)
		if err != nil || i > 8 { // guests are a part of user already
			continue
		}
		total += v
		if i == 4 || i == 5 {
			idle += v
		}
	}
	return idle, total
}

func memory() float64 {
	text, _ := os.ReadFile("/proc/meminfo")
	v := map[string]float64{}
	for line := range strings.Lines(string(text)) {
		if f := strings.Fields(line); len(f) > 1 {
			v[f[0]], _ = strconv.ParseFloat(f[1], 64)
		}
	}
	return 100 * (1 - v["MemAvailable:"]/max(v["MemTotal:"], 1))
}

func temperature() (float64, bool) {
	names, _ := filepath.Glob("/sys/class/hwmon/hwmon*/name")
	for _, name := range names {
		text, _ := os.ReadFile(name)
		if slices.Contains([]string{"coretemp", "k10temp", "zenpower"}, strings.TrimSpace(string(text))) {
			text, _ := os.ReadFile(filepath.Join(filepath.Dir(name), "temp1_input"))
			v, err := strconv.ParseFloat(strings.TrimSpace(string(text)), 64)
			return v / 1000, err == nil
		}
	}
	return 0, false
}

// nvidia follows the cards of Nvidia, when there are any.
func nvidia(ctx context.Context, emit func(map[string]any)) {
	cards := map[string]any{}
	order := []any{}
	c := command(ctx, "nvidia-smi", "--query-gpu=index,name,utilization.gpu,temperature.gpu", "--format=csv,noheader,nounits", "--loop=2")
	_ = lines(ctx, c, nil, func(line []byte) error {
		f := strings.Split(string(line), ", ")
		if len(f) != 4 {
			return nil
		}
		load, _ := strconv.ParseFloat(f[2], 64)
		heat, _ := strconv.ParseFloat(f[3], 64)
		name := strings.TrimPrefix(strings.TrimPrefix(f[1], "NVIDIA "), "GeForce RTX ")
		card := map[string]any{"name": name, "load": load, "temperature": heat}
		index, _ := strconv.Atoi(f[0])
		if cards[f[0]] == nil {
			order = append(order, card)
		}
		cards[f[0]] = card
		if index < len(order) {
			order = append([]any{}, order...) // the deck still reads the last one
			order[index] = card
		}
		emit(map[string]any{"gpus": order})
		return nil
	})
}
