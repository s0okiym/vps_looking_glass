// Command vlg runs the separate services or requests a bounded local probe.
package main

import (
	"context"
	"fmt"
	"log"
	"net"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/s0okiym/vps_looking_glass/internal/agent"
	"github.com/s0okiym/vps_looking_glass/internal/panel"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:]); err != nil {
		log.Fatal(err)
	}
}
func run(ctx context.Context, args []string) error {
	if len(args) > 0 {
		switch args[0] {
		case "agent":
			return agent.Run(ctx, os.Getenv("VLG_SYSTEM_ONLY") == "1")
		case "node":
			return panel.RunNode(ctx)
		case "web":
			return panel.Run(ctx)
		case "password":
			if os.Geteuid() != 0 {
				return fmt.Errorf("requires root")
			}
			pw, err := os.ReadFile("/etc/vlg/password")
			if err != nil {
				return err
			}
			fmt.Println(strings.TrimSpace(string(pw)))
			return nil
		case "diagnose":
			if os.Geteuid() != 0 {
				return fmt.Errorf("requires root")
			}
			c, err := net.DialTimeout("unixpacket", agent.Control, time.Second)
			if err != nil {
				return err
			}
			defer c.Close()
			c.SetDeadline(time.Now().Add(8 * time.Second))
			if _, err = c.Write([]byte(strings.Join(args[1:], " "))); err != nil {
				return err
			}
			var reply [512]byte
			n, err := c.Read(reply[:])
			if err != nil {
				return err
			}
			s := strings.TrimSpace(string(reply[:n]))
			if !strings.HasPrefix(s, "OK ") {
				return fmt.Errorf("diagnosis request: %s", s)
			}
			fmt.Println(s)
			return nil
		}
	}
	return fmt.Errorf("usage: vlg web | node | agent | password | diagnose block | diagnose sched UNIT.service")
}
