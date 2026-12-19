// Package agent supervises a fixed set of read-only probes. Commands are
// accepted only on a private local socket. There is no path from HTTP to it.
package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/s0okiym/vps_looking_glass/internal/metrics"
	"github.com/s0okiym/vps_looking_glass/internal/record"
)

const (
	Ingest  = "/run/vlg/ingest.sock"
	Control = "/run/vlg-agent/control.sock"
	helper  = "/usr/local/libexec/vlg-probe"
)

type request struct {
	command string
	reply   chan string
}

type event struct {
	mode, unit string
	data       map[string]json.RawMessage
	exit       bool
	err        error
}

func readProbe(ctx context.Context, events chan<- event, unit string, args ...string) {
	msg := event{mode: args[0], unit: unit}
	err := stream(ctx, func(data map[string]json.RawMessage) {
		select {
		case events <- event{mode: msg.mode, unit: unit, data: data}:
		case <-ctx.Done():
		}
	}, args...)
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	msg.err = err
	msg.exit = true
	select {
	case events <- msg:
	case <-time.After(time.Second):
	}
}

func stream(ctx context.Context, emit func(map[string]json.RawMessage), args ...string) error {
	cmd := exec.CommandContext(ctx, helper, args...)
	cmd.Stderr = os.Stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	reader, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err = cmd.Start(); err != nil {
		return err
	}
	sc := bufio.NewScanner(reader)
	for sc.Scan() {
		var data map[string]json.RawMessage
		if err = json.Unmarshal(sc.Bytes(), &data); err != nil {
			break
		}
		emit(data)
	}
	if err == nil {
		err = sc.Err()
	}
	if err != nil {
		_ = cmd.Process.Kill()
	}
	if e := cmd.Wait(); err == nil {
		err = e
	}
	return err
}

var validUnit = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_@.-]{0,112}\.service$`)

func parseCommand(s string) ([]string, string, error) {
	f := strings.Fields(s)
	if len(f) == 1 && f[0] == "block" {
		return f, "", nil
	}
	if len(f) == 2 && f[0] == "sched" && validUnit.MatchString(f[1]) {
		path := filepath.Join("/sys/fs/cgroup/system.slice", f[1])
		fi, err := os.Lstat(path)
		if err == nil && fi.IsDir() {
			return []string{"sched", path}, f[1], nil
		}
		return nil, "", fmt.Errorf("service cgroup not found")
	}
	return nil, "", fmt.Errorf("expected block or sched UNIT.service")
}

func serveControl(l net.Listener, requests chan<- request) {
	for {
		c, err := l.Accept()
		if err != nil {
			return
		}
		c.SetDeadline(time.Now().Add(6 * time.Second))
		var buf [256]byte
		n, err := c.Read(buf[:])
		if err == nil && n < len(buf) {
			reply := make(chan string, 1)
			select {
			case requests <- request{string(buf[:n]), reply}:
				select {
				case s := <-reply:
					fmt.Fprintln(c, s)
				case <-time.After(5 * time.Second):
					fmt.Fprintln(c, "ERROR probe start timed out")
				}
			case <-time.After(time.Second):
				fmt.Fprintln(c, "ERROR agent busy")
			}
		}
		c.Close()
	}
}

// A message never contains client addresses, arbitrary command lines or payload data.
func send(p record.Point) error {
	data, err := json.Marshal(p)
	if err != nil {
		return err
	}
	c, err := net.DialTimeout("unixgram", Ingest, 100*time.Millisecond)
	if err != nil {
		return err
	}
	defer c.Close()
	c.SetWriteDeadline(time.Now().Add(100 * time.Millisecond))
	_, err = c.Write(data)
	return err
}

type batch struct {
	p           record.Point
	frames      int
	trackTunnel bool
}

func (b *batch) add(e event) {
	if e.mode == "net" {
		b.frames++
	} else {
		b.p.Unit = e.unit
		b.p.M["probe."+e.mode] = 1
	}
	for k, raw := range e.data {
		// The fixed probe schema includes an all-zero tunnel lane even on
		// nodes without a dedicated tunnel client. It is not a measurement.
		if !b.trackTunnel && e.mode == "net" && strings.HasPrefix(k, "tunnel.") {
			continue
		}
		name := e.mode + "." + k
		if len(raw) > 0 && raw[0] == '[' {
			var bins []uint64
			if json.Unmarshal(raw, &bins) == nil {
				b.p.AddHistogram(name, bins)
			}
		} else {
			var value uint64
			if json.Unmarshal(raw, &value) == nil {
				b.p.M[name] += float64(value)
			}
		}
	}
}

func (b *batch) finish(now time.Time, elapsed float64, base map[string]float64, tunnel bool) record.Point {
	p := b.p
	p.T = now.Unix()
	p.M["interval"] = elapsed
	p.M["probe.net"] = 0
	if b.trackTunnel {
		p.M["probe.tunnel"] = 0
		if tunnel && b.frames > 0 {
			p.M["probe.tunnel"] = 1
		}
	}
	if b.frames > 0 {
		p.M["probe.net"] = 1
		for k := range p.M {
			if strings.HasPrefix(k, "net.") {
				p.M[k] /= float64(b.frames)
			}
		}
	}
	for k, v := range base {
		p.M[k] = v
	}
	for _, name := range []string{"probe.sched", "probe.block"} {
		if _, ok := p.M[name]; !ok {
			p.M[name] = 0
		}
	}
	p.Summarize()
	b.p, b.frames = record.New(0), 0
	return p
}

// startDeep hands cancellation ownership to the event loop. The C helper
// has its own alarm as a second bound independent of this watchdog.
func startDeep(ctx context.Context, events chan<- event, unit string, args []string) context.CancelFunc {
	deepCtx, cancel := context.WithTimeout(ctx, 65*time.Second)
	go readProbe(deepCtx, events, unit, args...)
	return cancel
}

func Run(ctx context.Context, systemOnly bool) error {
	ctx, shutdown := context.WithCancel(ctx)
	defer shutdown()
	if err := os.Remove(Control); err != nil && !os.IsNotExist(err) {
		return err
	}
	l, err := net.Listen("unixpacket", Control)
	if err != nil {
		return err
	}
	defer l.Close()
	if err = os.Chmod(Control, 0600); err != nil {
		return err
	}
	requests := make(chan request)
	go serveControl(l, requests)
	events := make(chan event, 16)
	var cancelNet, cancelDeep context.CancelFunc
	var waiting chan string
	var retry time.Time
	var port int
	var changed bool
	col := metrics.New()
	startNet := func() {
		port = col.TunnelPort()
		args := []string{"net"}
		if port > 0 {
			args = append(args, "--tunnel-port", strconv.Itoa(port))
		}
		var netCtx context.Context
		netCtx, cancelNet = context.WithCancel(ctx)
		go readProbe(netCtx, events, "", args...)
	}
	if !systemOnly {
		startNet()
	}
	col.Sample() // prime counter deltas
	last := time.Now()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	checkPort := time.NewTicker(30 * time.Second)
	defer checkPort.Stop()
	window := batch{p: record.New(0), trackTunnel: col.TracksTunnel()}
	cold := true
	failed := false
	for {
		select {
		case <-ctx.Done():
			return nil
		case req := <-requests:
			if cancelDeep != nil || systemOnly || len(window.p.H) > 0 {
				req.reply <- "ERROR diagnostics busy or disabled"
				continue
			}
			args, unit, err := parseCommand(req.command)
			if err != nil {
				req.reply <- "ERROR " + err.Error()
				continue
			}
			waiting = req.reply
			cancelDeep = startDeep(ctx, events, unit, args)
		case e := <-events:
			if !e.exit {
				window.add(e)
				if e.mode != "net" && waiting != nil {
					waiting <- "OK " + e.mode + " sampling for 60s"
					waiting = nil
				}
				continue
			}
			if e.mode == "net" {
				cancelNet()
				cancelNet = nil
				if changed {
					changed = false
					startNet()
				} else {
					retry = time.Now().Add(time.Minute)
					log.Printf("network probe exited (%v), using basic metrics, retry in 60s", e.err)
				}
			} else {
				cancelDeep()
				cancelDeep = nil
				if waiting != nil {
					waiting <- "ERROR probe failed to attach, see service journal"
					waiting = nil
				}
				log.Printf("%s probe stopped, status: %v", e.mode, e.err)
			}
		case <-checkPort.C:
			if cancelNet != nil && !changed && col.TracksTunnel() && col.TunnelPort() != port {
				changed = true
				cancelNet()
			}
		case now := <-tick.C:
			if !systemOnly && cancelNet == nil && now.After(retry) {
				startNet()
			}
			deep := cancelDeep != nil || window.p.M["probe.block"] == 1 || window.p.M["probe.sched"] == 1
			if !cold && !deep && now.Sub(last) < 4900*time.Millisecond {
				continue
			}
			if cold && !systemOnly && window.frames == 0 && now.Sub(last) < 2*time.Second {
				continue
			}
			p := window.finish(now, now.Sub(last).Seconds(), col.Sample(), port > 0)
			cold = false
			last = now
			err := send(p)
			if err != nil && !failed {
				log.Printf("sample delivery failed: %v", err)
			}
			failed = err != nil
		}
	}
}
