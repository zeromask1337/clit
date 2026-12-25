"""Compare fresh clit processes using an isolated profile and a fake v3 daemon."""
import argparse
from contextlib import contextmanager
import json
import os
from pathlib import Path
import platform
import socket
import statistics
import subprocess
import tempfile
import threading
import time

BIN = Path(__file__).resolve().parents[1] / "bin"
CASES = {
    "version": ["--version"],
    "catalog": ["commands"],
    "send-preview": ["send", "me", "--text", "Hello", "--dry-run"],
    "history-socket": ["history", "-123", "--limit", "10"],
    "status": ["status"],
    "markdown-preview": ["send", "me", "--text", "**Hello**", "--format", "markdown", "--dry-run"],
    "html-preview": ["send", "me", "--text", "<b>Hello</b>", "--format", "html", "--dry-run"],
    "stats-list": ["stats", "list"],
}


@contextmanager
def mock_history(directory):
    reply = {"ok": True, "action": "history", "chat": -123, "ms": 0,
             "messages": [{"id": i, "chat": -123, "text": "synthetic " * 16}
                          for i in range(10, 0, -1)]}
    payload = (json.dumps(reply, separators=(",", ":")) + "\n").encode()
    done = threading.Event()
    with socket.socket(socket.AF_UNIX) as server:
        server.bind(str(directory / "clit.sock"))
        server.listen()
        server.settimeout(0.1)

        def serve():
            while not done.is_set():
                try:
                    conn, _ = server.accept()
                except socket.timeout:
                    continue
                with conn:
                    conn.settimeout(2)
                    with conn.makefile("rb") as stream:
                        req = json.loads(stream.readline(256 * 1024))
                    if (req["Op"], req["Target"], req["Limit"]) != ("v3/history", "-123", 10):
                        raise ValueError("unexpected daemon request")
                    conn.sendall(payload)

        thread = threading.Thread(target=serve, daemon=True)
        thread.start()
        try:
            yield
        finally:
            done.set()
            thread.join()


def measure(binary, args, env, actions):
    start = time.perf_counter_ns()
    pid = os.posix_spawn(binary, [str(binary), *args], env, file_actions=actions)
    _, status, usage = os.wait4(pid, 0)
    elapsed = (time.perf_counter_ns() - start) / 1e6
    if status:
        raise RuntimeError(f"{binary} {args} failed with status {status}")
    rss = usage.ru_maxrss / (1024 ** 2 if platform.system() == "Darwin" else 1024)
    return elapsed, rss


def run(programs, n, warmup, home):
    env = dict(os.environ, CLIT_HOME=str(home), CLIT_PROFILE="bench")
    directory = home / "bench"
    directory.mkdir(mode=0o700)
    # Pre-seed an empty SQLite archive using the first binary so stats-list reads a real DB
    tg_file = home / "tg.json"
    tg_file.write_text(json.dumps({
        "status": "ok",
        "response": [{"period": "2026-01-01", "participants_count": 100}],
    }))
    subprocess.check_output([programs[0], "stats", "import-tgstat", "-1001234567890", "--file", str(tg_file)], env=env, timeout=5)
    results = {}
    with mock_history(directory), open(os.devnull, "r+b") as null:
        actions = [(os.POSIX_SPAWN_DUP2, null.fileno(), fd) for fd in (0, 1, 2)]
        for case, args in CASES.items():
            output = [subprocess.check_output([p, *args], env=env, timeout=5) for p in programs]
            if len(output) == 2 and output[0] != output[1] and json.loads(output[0]) != json.loads(output[1]):
                raise RuntimeError(f"output mismatch in {case}")
            samples = {p: [] for p in programs}
            for i in range(warmup + n):
                order = programs if i % 2 == 0 else programs[::-1]
                for binary in order:
                    sample = measure(binary, args, env, actions)
                    if i >= warmup:
                        samples[binary].append(sample)
            results[case] = {}
            for binary, pairs in samples.items():
                ms, rss = zip(*pairs)
                results[case][binary.name] = {
                    "median_ms": round(statistics.median(ms), 3),
                    "p95_ms": round(statistics.quantiles(ms, n=20, method="inclusive")[18], 3),
                    "median_peak_rss_mib": round(statistics.median(rss), 3),
                }
    return results


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--runs", type=int, default=100)
    parser.add_argument("--warmup", type=int, default=10)
    parser.add_argument("--baseline", type=Path, default=None, help="Optional baseline binary to compare against")
    parser.add_argument("--candidate", type=Path, default=BIN / "clit")
    options = parser.parse_args()
    if options.runs < 2 or options.warmup < 0:
        parser.error("need at least two runs and nonnegative warmup")
    programs = [p for p in [options.baseline, options.candidate] if p is not None]
    with tempfile.TemporaryDirectory(dir="/tmp", prefix="clit-bench-") as tmp:
        report = {"host": platform.platform(), "runs": options.runs, "warmup": options.warmup,
                  "bytes": {p.name: p.stat().st_size for p in programs},
                  "cases": run(programs, options.runs, options.warmup, Path(tmp))}
        print(json.dumps(report, indent=2))
