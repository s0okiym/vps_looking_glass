"""Helper CLI checks. Kernel integration tests require an explicit --live."""

import json
import os
from pathlib import Path
import selectors
import socket
import subprocess
import sys
import tempfile
import time
import unittest

LIVE = "--live" in sys.argv
if LIVE:
    sys.argv.remove("--live")
CMD = "./build/vlg-probe"


class Arguments(unittest.TestCase):
    def test_usage(self):
        for opts in (
            (), ("packet",), ("net", "0"), ("net", "--tunnel-port", "-1"),
            ("net", "--tunnel-port", "ssh"), ("net", "--tunnel-port", "65536"),
            ("net", "--tunnel-port", "0"), ("sched",), ("block", "forever"),
            ("sched", "/proc/self"), ("sched", "/sys/fs/cgroup/"),
            ("sched", "/sys/fs/cgroup/cgroup.threads"),
        ):
            with self.subTest(args=opts):
                result = subprocess.run([CMD, *opts], capture_output=True, timeout=2)
                self.assertEqual(result.returncode, 2)
                self.assertFalse(result.stdout)
                self.assertIn(b"usage:", result.stderr)


@unittest.skipUnless(LIVE, "explicit 'make smoke' required")
class Live(unittest.TestCase):
    def start(self, *args):
        process = subprocess.Popen([CMD, *args], stdout=subprocess.PIPE, bufsize=0)

        def finish():
            if process.poll() is None:
                process.terminate()
            try:
                process.wait(timeout=3)
            except subprocess.TimeoutExpired:
                process.kill()
                process.wait()
                raise
            finally:
                process.stdout.close()

        self.addCleanup(finish)
        self.sample(process)  # discard the initial interval to synchronize
        return process

    def sample(self, process):
        with selectors.DefaultSelector() as selector:
            selector.register(process.stdout, selectors.EVENT_READ)
            self.assertTrue(selector.select(4), "No BPF snapshot within 4 seconds")
            data = process.stdout.readline()
        self.assertTrue(data, "probe stopped, inspect the libbpf log")
        row = json.loads(data)
        for key, value in row.items():
            if isinstance(value, list):
                self.assertEqual(len(value), 17, key)
                self.assertTrue(all(type(n) is int and n >= 0 for n in value), key)
            else:
                self.assertIs(type(value), int, key)
                self.assertGreaterEqual(value, 0, key)
        return row

    def test_loopback_and_deltas(self):
        # Use a private test listener. No connections to production services.
        with socket.socket() as listener:
            listener.bind(("127.0.0.1", 0))
            listener.listen()
            addr = listener.getsockname()
            proc = self.start("net", "--tunnel-port", str(addr[1]))
            with socket.create_connection(addr, timeout=1) as client:
                connection, _ = listener.accept()
                with connection:
                    client.shutdown(socket.SHUT_WR)
                    connection.recv(1)
            row = self.sample(proc)
            self.assertEqual(set(row), {
                f"{lane}.{ev}"
                for lane in ["edge", "stream", "web", "studio", "tts", "design",
                             "sfx", "llm", "tunnel", "other"]
                for ev in ["established", "closed", "retrans", "synack"]
            })
            self.assertEqual(row["tunnel.established"], 1)
            self.assertEqual(row["tunnel.closed"], 1)
            self.assertEqual(self.sample(proc)["tunnel.established"], 0)

    def test_scheduler(self):
        group = Path("/sys/fs/cgroup") / Path("/proc/self/cgroup").read_text().strip().split("::/")[1]
        if group == Path("/sys/fs/cgroup"):
            self.skipTest("run from a nested cgroup v2 scope")
        proc = self.start("sched", str(group))
        for _ in range(10):
            time.sleep(0.01)
        row = self.sample(proc)
        self.assertEqual(set(row), {"wake", "preempt", "misses", "errors"})
        self.assertGreater(sum(row["wake"]), 0)
        self.assertEqual(row["errors"], 0)

    def test_block(self):
        proc = self.start("block")
        with tempfile.TemporaryFile(dir="build") as test_file:
            test_file.write(b"a" * 4096)
            test_file.flush()
            os.fsync(test_file.fileno())
        row = self.sample(proc)
        self.assertEqual(set(row), {"read", "write", "misses", "errors", "requeues"})
        self.assertGreater(sum(row["write"]), 0, "use a block-backed checkout")


if __name__ == "__main__":
    unittest.main()
