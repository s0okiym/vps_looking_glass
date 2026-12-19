package metrics

import (
	"encoding/binary"
	"net/netip"
	"sort"
	"syscall"
	"time"
)

// Linux UAPI constants from linux/{sock_diag,inet_diag,netlink,tcp}.h.
// Netlink integers and tcp_info use native byte order, ports use network order.
const (
	sockDiagByFamily = 20
	inetDiagInfo     = 2
	inetDiagCgroupID = 21
	nlmDumpIntr      = 0x10
	diagRequestSize  = 56
	diagMessageSize  = 72
	tcpRTTOffset     = 68 // tcpi_rtt in struct tcp_info, microseconds
	tcpEstablished   = 1
	maxSockets       = 65536
)

var native = binary.NativeEndian
var listeners = map[uint16]string{
	443: "edge", 8443: "stream", 8444: "web", 18086: "studio",
	28100: "tts", 28101: "design", 28102: "sfx", 28103: "llm",
}

type link struct {
	count int
	rtt   []uint32
}

type snapshot struct {
	groups     map[string]*link
	tunnelID   uint64
	tunnelPort int
	hasGroup   bool
	total      int
}

func newSnapshot(tunnelID uint64) *snapshot {
	s := &snapshot{groups: make(map[string]*link), tunnelID: tunnelID}
	for _, k := range listeners {
		s.groups[k] = &link{}
	}
	s.groups["other"] = &link{}
	if tunnelID != 0 {
		s.groups["tunnel"] = &link{}
	}
	return s
}

// TracksTunnel reports whether the node runs a dedicated SSH tunnel client.
// The unit may temporarily disappear during a restart.
func (c *Collector) TracksTunnel() bool { return c.services["tunnel"] != "" }

func (c *Collector) tunnelID() uint64 {
	if !c.TracksTunnel() {
		return 0
	}
	return groupID(serviceDir(c.services["tunnel"]))
}

// TunnelPort is the local ephemeral port of the external SSH connection. A
// missing or ambiguous cgroup match must never classify an unrelated socket.
func (c *Collector) TunnelPort() int {
	id := c.tunnelID()
	if id == 0 {
		return 0
	}
	s, err := sockets(id)
	if err != nil || s.tunnelPort <= 0 {
		return 0
	}
	return s.tunnelPort
}

func sockets(tunnelID uint64) (*snapshot, error) {
	fd, err := syscall.Socket(syscall.AF_NETLINK, syscall.SOCK_RAW|syscall.SOCK_CLOEXEC, syscall.NETLINK_INET_DIAG)
	if err != nil {
		return nil, err
	}
	defer syscall.Close(fd)
	tv := syscall.NsecToTimeval((150 * time.Millisecond).Nanoseconds())
	if err = syscall.SetsockoptTimeval(fd, syscall.SOL_SOCKET, syscall.SO_RCVTIMEO, &tv); err != nil {
		return nil, err
	}
	s := newSnapshot(tunnelID)
	deadline := time.Now().Add(400 * time.Millisecond)
	buf := make([]byte, 64<<10)
	for _, family := range []byte{syscall.AF_INET, syscall.AF_INET6} {
		err = s.dump(fd, family, buf, deadline)
		if err != nil {
			if family == syscall.AF_INET6 && (err == syscall.EAFNOSUPPORT || err == syscall.EPROTONOSUPPORT) {
				continue
			}
			return nil, err
		}
	}
	return s, nil
}

func (s *snapshot) dump(fd int, family byte, buf []byte, deadline time.Time) error {
	var req [syscall.NLMSG_HDRLEN + diagRequestSize]byte
	native.PutUint32(req[:], uint32(len(req)))
	native.PutUint16(req[4:], sockDiagByFamily)
	native.PutUint16(req[6:], syscall.NLM_F_REQUEST|syscall.NLM_F_DUMP)
	native.PutUint32(req[8:], uint32(family)) // sequence per family on a fresh socket
	body := req[syscall.NLMSG_HDRLEN:]
	body[0], body[1], body[2] = family, syscall.IPPROTO_TCP, 1<<(inetDiagInfo-1)
	native.PutUint32(body[4:], 1<<tcpEstablished)
	addr := syscall.SockaddrNetlink{Family: syscall.AF_NETLINK}
	if err := syscall.Sendto(fd, req[:], 0, &addr); err != nil {
		return err
	}
	// A partial dump must not look like a sudden drop in connections.
	for time.Now().Before(deadline) {
		n, _, flags, from, err := syscall.Recvmsg(fd, buf, nil, 0)
		if err == syscall.EINTR {
			continue
		}
		if err != nil {
			return err
		}
		sender, ok := from.(*syscall.SockaddrNetlink)
		if !ok || sender.Pid != 0 || n == 0 || flags&syscall.MSG_TRUNC != 0 {
			return syscall.EPROTO
		}
		messages, err := syscall.ParseNetlinkMessage(buf[:n])
		if err != nil {
			return err
		}
		for _, msg := range messages {
			if msg.Header.Seq != uint32(family) || msg.Header.Flags&nlmDumpIntr != 0 {
				return syscall.EINTR
			}
			switch msg.Header.Type {
			case syscall.NLMSG_DONE, syscall.NLMSG_ERROR:
				if len(msg.Data) >= 4 {
					if code := int32(native.Uint32(msg.Data)); code < 0 {
						return syscall.Errno(-code)
					}
				}
				if msg.Header.Type == syscall.NLMSG_DONE {
					return nil
				}
				if len(msg.Data) < 4 {
					return syscall.EPROTO
				}
			case sockDiagByFamily:
				if err := s.observe(msg.Data); err != nil {
					return err
				}
			default:
				return syscall.EPROTO
			}
		}
	}
	return syscall.ETIMEDOUT
}

func loopback(family byte, b []byte) bool {
	if family == syscall.AF_INET {
		return b[0] == 127
	}
	addr := netip.AddrFrom16([16]byte(b))
	return addr.Unmap().IsLoopback()
}

// Only aggregate counts and RTT leave this function. Do not retain the raw
// netlink buffer, IPs, remote ports or cookies.
func (s *snapshot) observe(b []byte) error {
	if len(b) < diagMessageSize {
		return syscall.EPROTO
	}
	if b[1] != tcpEstablished {
		return nil
	}
	s.total++
	if s.total > maxSockets {
		return syscall.EOVERFLOW
	}
	local := binary.BigEndian.Uint16(b[4:6])
	remote := binary.BigEndian.Uint16(b[6:8])
	group := listeners[local]
	bothLocal := loopback(b[0], b[8:24]) && loopback(b[0], b[24:40])
	if bothLocal {
		// Prefer the known listener. Otherwise use the lower port direction.
		knownLocal := group != ""
		knownRemote := listeners[remote] != ""
		if (!knownLocal && knownRemote) || (knownLocal == knownRemote && local > remote) {
			return nil
		}
	}
	var cg uint64
	var rtt uint32
	for attrs := b[diagMessageSize:]; len(attrs) > 0; {
		if len(attrs) < 4 {
			return syscall.EPROTO
		}
		length := int(native.Uint16(attrs))
		aligned := (length + 3) &^ 3
		if length < 4 || aligned > len(attrs) {
			return syscall.EPROTO
		}
		val := attrs[4:length]
		switch native.Uint16(attrs[2:4]) & 0x3fff {
		case inetDiagInfo:
			if len(val) >= tcpRTTOffset+4 {
				rtt = native.Uint32(val[tcpRTTOffset:])
			}
		case inetDiagCgroupID:
			if len(val) == 8 {
				cg = native.Uint64(val)
				s.hasGroup = true
			}
		}
		attrs = attrs[aligned:]
	}
	if !bothLocal && s.tunnelID != 0 && cg == s.tunnelID {
		group = "tunnel"
		if s.tunnelPort == 0 {
			s.tunnelPort = int(local)
		} else {
			s.tunnelPort = -1
		}
	}
	if group == "" {
		group = "other"
	}
	g := s.groups[group]
	g.count++
	if rtt > 0 {
		g.rtt = append(g.rtt, rtt)
	}
	return nil
}

func (s *snapshot) export(out map[string]float64) {
	for group, g := range s.groups {
		// Older kernels can expose the service cgroup without exporting
		// INET_DIAG_CGROUP_ID on sockets. Do not invent a zero in this case.
		if group == "tunnel" && s.total > 0 && !s.hasGroup {
			continue
		}
		prefix := "rtt." + group + "."
		n := len(g.rtt)
		out[prefix+"count"] = float64(g.count)
		out[prefix+"samples"] = float64(n)
		if n == 0 {
			continue
		}
		sort.Slice(g.rtt, func(i, j int) bool { return g.rtt[i] < g.rtt[j] })
		out[prefix+"p50_ms"] = float64(g.rtt[(50*n-1)/100]) / 1000
		out[prefix+"p95_ms"] = float64(g.rtt[(95*n-1)/100]) / 1000
	}
}
