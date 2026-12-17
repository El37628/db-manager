#!/usr/bin/env python3
"""Measure DB Manager against the disposable Compose benchmark fixture."""

from __future__ import annotations

import argparse
from concurrent.futures import ThreadPoolExecutor
from contextlib import contextmanager
import http.cookiejar
import json
import math
import os
from pathlib import Path
import platform
import subprocess
import tempfile
import threading
import time
import urllib.request

SCHEMA = "dbmanager_sandbox"
BOOTSTRAP = "phase7-disposable-bootstrap-secret"
PASSWORD = "phase7-disposable-admin-pass"
TIERS = {"100k": 100_000, "1m": 1_000_000, "10m": 10_000_000, "100m": 100_000_000}


class Client:
    def __init__(self, address):
        self.address = address
        self.cookies = http.cookiejar.CookieJar()
        self.opener = urllib.request.build_opener(
            urllib.request.ProxyHandler({}), urllib.request.HTTPCookieProcessor(self.cookies)
        )
        self.csrf = ""
        self.token = ""

    def request(self, route, data=None, content_type="application/json", method=None):
        if isinstance(data, dict):
            data = json.dumps(data).encode()
        headers = {"Content-Type": content_type, "X-CSRF-Token": self.csrf}
        if self.token:
            headers["Authorization"] = "Bearer " + self.token
        return self.opener.open(urllib.request.Request(
            self.address + route, data, method=method, headers=headers,
        ), timeout=25)

    def json(self, route, data=None, method=None):
        with self.request(route, data, method=method) as response:
            return json.load(response)


@contextmanager
def server(binary, port, artifacts=None, gomaxprocs=None):
    with tempfile.TemporaryDirectory(prefix="dbm-bench-") as directory:
        log = artifacts / "server.log" if artifacts else Path(directory) / "server.log"
        env = {key: val for key, val in os.environ.items() if not key.startswith("APP_")}
        env.update({
            "APP_LISTEN_ADDR": "127.0.0.1:0",
            "APP_DATA_DIR": directory,
            "APP_BOOTSTRAP_SECRET": BOOTSTRAP,
            "APP_MASTER_KEY": "0123456789abcdef" * 4,
            "APP_SECURE_COOKIES": "false",
            "APP_ALLOW_LOOPBACK_DB": "true",
            "APP_ALLOWED_DB_PORTS": str(port),
            "APP_LOG_LEVEL": "info",
            "APP_RATE_LIMIT_RPS": "1000",
            "APP_RATE_LIMIT_BURST": "2000",
            "APP_POOL_MAX_OPEN_PER_PROFILE": "16",
            "APP_QUERY_MAX_ACTIVE_PER_USER": "8",
            "APP_QUERY_MAX_ACTIVE_PER_PROFILE": "16",
        })
        if gomaxprocs is not None:
            env["GOMAXPROCS"] = str(gomaxprocs)
        with log.open("w") as stream:
            start = time.perf_counter()
            process = subprocess.Popen([str(Path(binary).resolve())], env=env, stdout=stream, stderr=stream)
            try:
                until = time.monotonic() + 15
                address = None
                while time.monotonic() < until and process.poll() is None:
                    for line in log.read_text().splitlines():
                        item = json.loads(line)
                        if item.get("msg") == "db-manager server listening":
                            address = "http://" + item["addr"]
                            break
                    if address:
                        break
                    time.sleep(0.02)
                assert address, "database manager did not bind to loopback"
                assert Client(address).json("/api/v1/ready")["status"] == "ready"
                yield process, address, (time.perf_counter() - start) * 1000
            finally:
                if process.poll() is None:
                    process.terminate()
                    try:
                        process.wait(timeout=18)
                    except subprocess.TimeoutExpired:
                        process.kill()
                        process.wait()
                        raise


def account(client, bootstrap=False):
    client.csrf = client.json("/api/v1/auth/csrf")["csrf_token"]
    body = {"username": "admin", "password": PASSWORD}
    if bootstrap:
        body.update(display_name="Benchmark administrator", bootstrap_secret=BOOTSTRAP)
    response = client.json("/api/v1/setup" if bootstrap else "/api/v1/auth/login", body)
    client.csrf = response["csrf_token"]


def setup(address, port, writable=False):
    client = Client(address)
    account(client, True)
    profile = {
        "name": "Disposable benchmark", "dialect": "mysql", "host": "127.0.0.1",
        "port": port, "default_database": SCHEMA, "tls_mode": "preferred",
        "username": "dbm_viewer", "password": "dev-only-viewer-pass", "read_only": not writable,
    }
    if writable:
        profile.update(write_username="dbm_operator", write_password="dev-only-operator-pass")
    result = client.json("/api/v1/connections", profile)
    return client, result["connection"]["id"]


def raw(client, conn, sql, max_rows=100):
    query = client.json(f"/api/v1/connections/{conn}/queries",
                        {"schema": SCHEMA, "sql": sql, "max_rows": max_rows})
    rows = []
    terminal = None
    size = 0
    with client.request(f"/api/v1/queries/{query['query_id']}/stream") as stream:
        for line in stream:
            size += len(line)
            frame = json.loads(line)
            if frame["type"] == "rows":
                rows.extend(frame["rows"])
            if frame["type"] == "terminal":
                terminal = frame
    assert terminal and terminal["status"] == "completed", terminal
    return rows, size


def stats(samples):
    ordered = sorted(samples)
    def percentile(q):
        return round(ordered[max(0, math.ceil(q * len(ordered)) - 1)], 3)
    return {"n": len(samples), "p50_ms": percentile(.5), "p95_ms": percentile(.95),
            "p99_ms": percentile(.99), "samples_ms": samples}


def measure(iterations, workers, run):
    results = []
    def sample(i):
        before = time.perf_counter_ns()
        result = run(i)
        return (time.perf_counter_ns() - before) / 1e6, result
    with ThreadPoolExecutor(max_workers=workers) as executor:
        for value, result in executor.map(sample, range(iterations)):
            results.append(value)
    return stats(results)


def process_sample(pid):
    proc = Path("/proc") / str(pid)
    status = proc.joinpath("status").read_text().splitlines()
    return {
        "rss_kib": int(next(line.split()[1] for line in status if line.startswith("VmRSS:"))),
        "threads": int(next(line.split()[1] for line in status if line.startswith("Threads:"))),
        "fd": len(list(proc.joinpath("fd").iterdir())),
        "cpu_ms": sum(int(x) for x in proc.joinpath("stat").read_text().rsplit(")", 1)[1].split()[11:13])
        * 1000 // os.sysconf("SC_CLK_TCK"),
        "time_ms": time.monotonic_ns() // 1_000_000,
    }


def await_job(client, job):
    stop = time.monotonic() + 45
    while time.monotonic() < stop:
        result = client.json("/api/v1/jobs/" + job["id"])
        if result["status"] not in ("queued", "running"):
            assert result["status"] == "completed", result
            return result
        time.sleep(.2)
    raise AssertionError("transfer job exceeded benchmark deadline")


def transfers(client, conn):
    target = {"connection_id": conn, "schema": SCHEMA}
    start = time.perf_counter()
    export = await_job(client, client.json("/api/v1/exports", dict(
        target, table="bench_export", format="csv", csv_mode="raw")))
    ready = time.perf_counter()
    size = 0
    with client.request(f"/api/v1/jobs/{export['id']}/download") as response:
        for block in iter(lambda: response.read(65536), b""):
            size += len(block)
    assert export["processed_bytes"] == size and export["processed_rows"] > 1000
    boundary = "dbm-phase7-fixture"
    options = json.dumps(dict(target, table="bench_import", mode="transactional",
                              encoding="plain", mapping={"id": "id", "payload": "payload"}))
    csv = "id,payload\n" + "".join(f"{i},phase7 synthetic row {i}\n" for i in range(1, 1001))
    body = (
        f"--{boundary}\r\nContent-Disposition: form-data; name=\"options\"\r\n\r\n{options}\r\n"
        f"--{boundary}\r\nContent-Disposition: form-data; name=\"file\"; filename=\"fixture.csv\"\r\n"
        f"Content-Type: text/csv\r\n\r\n{csv}\r\n--{boundary}--\r\n"
    ).encode()
    start_import = time.perf_counter()
    with client.request("/api/v1/imports", body, f"multipart/form-data; boundary={boundary}") as response:
        imported = await_job(client, json.load(response))
    assert imported["committed_rows"] == 1000, imported
    return {
        "export_rows": export["processed_rows"], "export_bytes": size,
        "export_to_ready_ms": (ready - start) * 1000,
        "export_mib_per_second": size / (1 << 20) / (ready - start),
        "import_rows": imported["committed_rows"], "import_ms": (time.perf_counter() - start_import) * 1000,
    }


def recover_query(client, conn):
    pending = client.json(f"/api/v1/connections/{conn}/queries",
                          {"schema": SCHEMA, "sql": "SELECT SLEEP(5) AS wait_fixture"})
    identifier = pending["query_id"]
    client.json(f"/api/v1/queries/{identifier}/cancel", {})
    stopped = client.json(f"/api/v1/queries/{identifier}")
    assert stopped["status"] == "cancelled", stopped
    return {"cancelled_reservation": stopped["status"],
            "rows_after_cancellation": len(raw(client, conn, "SELECT 1 AS recovered")[0])}


def browser(address, conn, output):
    from playwright.sync_api import expect, sync_playwright
    with sync_playwright() as p:
        b = p.chromium.launch()
        context = b.new_context(viewport={"width": 1440, "height": 900}, reduced_motion="reduce")
        api = Client(address)
        account(api)
        context.add_cookies([
            {"name": cookie.name, "value": cookie.value, "url": address} for cookie in api.cookies
        ])
        page = context.new_page()
        page.goto(f"{address}/connections/{conn}/schemas/{SCHEMA}/tables/bench_events_100k")
        expect(page.get_by_role("grid")).to_be_visible(timeout=15000)
        page.get_by_role("tab", name="Workspace", exact=True).click()
        expect(page.locator("main")).to_be_focused()
        page.get_by_role("tab", name="bench_events_100k", exact=False).click()
        expect(page.get_by_role("grid")).to_be_visible(timeout=15000)
        expect(page.locator("main")).to_be_focused()
        session = context.new_cdp_session(page)
        session.send("Performance.enable")
        before = {metric["name"]: metric["value"] for metric in session.send("Performance.getMetrics")["metrics"]}
        timings = page.get_by_role("grid").evaluate("""async grid => {
          const scrollable = [grid, ...grid.querySelectorAll('*')].find(node => node.scrollHeight > node.clientHeight + 100 &&
            /(auto|scroll)/.test(getComputedStyle(node).overflowY));
          if (!scrollable) throw new Error('Grid scroll region unavailable');
          const timings = [];
          let last = performance.now();
          while (timings.length < 90) {
            await new Promise(requestAnimationFrame);
            const now = performance.now();
            timings.push(now - last);
            last = now;
            scrollable.scrollTop = (timings.length * 28) % (scrollable.scrollHeight - scrollable.clientHeight);
          }
          return timings;
        }""")
        after = {metric["name"]: metric["value"] for metric in session.send("Performance.getMetrics")["metrics"]}
        page.screenshot(path=str(output / "grid-benchmark.png"))

        page.get_by_role("tab", name="SQL", exact=True).click()
        page.get_by_label("SQL query editor").fill("SELECT SLEEP(10) AS held_fixture")
        page.get_by_role("button", name="Run query", exact=True).click()
        expect(page.get_by_role("button", name="Cancel", exact=True)).to_be_enabled()
        page.get_by_role("tab", name="Workspace", exact=True).click()
        page.get_by_role("tab", name="SQL", exact=True).click()
        expect(page.get_by_role("button", name="Run query", exact=True)).to_be_enabled()
        expect(page.get_by_role("button", name="Cancel", exact=True)).to_be_disabled()
        return {"browser": b.version, "route_exit_cancels_query": True, "scroll_frame_ms": stats(timings),
                "heap_used_start": before["JSHeapUsedSize"], "heap_used_end": after["JSHeapUsedSize"]}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--server-bin", required=True)
    parser.add_argument("--mysql-port", type=int, required=True)
    parser.add_argument("--tiers", default="100k,1m,10m")
    parser.add_argument("--iterations", type=int, default=30)
    parser.add_argument("--soak-seconds", type=int, default=60)
    parser.add_argument("--artifacts", type=Path, required=True)
    args = parser.parse_args()
    args.artifacts.mkdir(parents=True, exist_ok=True)
    tiers = args.tiers.split(",")
    with server(args.server_bin, args.mysql_port, args.artifacts) as (process, address, ready_ms):
        client, conn = setup(address, args.mysql_port, True)
        reader = Client(address)
        account(reader)
        cookies = "; ".join(f"{item.name}={item.value}" for item in reader.cookies)
        def page(table, **extra):
            data = dict(schema=SCHEMA, table=table, page_size=100, **extra)
            request = urllib.request.Request(
                address + f"/api/v1/connections/{conn}/browse", json.dumps(data).encode(),
                headers={"Content-Type": "application/json", "Cookie": cookies, "X-CSRF-Token": reader.csrf},
            )
            with urllib.request.build_opener(urllib.request.ProxyHandler({})).open(request, timeout=15) as response:
                body = json.load(response)
            assert 0 < len(body["rows"]) <= 100 and not body.get("total_exact") and not body.get("row_count_exact")
            return body
        report = {"host": platform.platform(), "cpus": os.cpu_count(), "cold_readiness_ms": ready_ms,
                  "version": client.json("/api/v1/health")["version"], "scenarios": {}, "resources": []}
        stop = threading.Event()
        def sample():
            while not stop.is_set():
                report["resources"].append(process_sample(process.pid))
                stop.wait(.25)
        thread = threading.Thread(target=sample, daemon=True)
        thread.start()
        try:
            for tier in tiers:
                table = f"bench_events_{tier}"
                first = page(table)
                assert len(first["rows"]) == 100
                for workers in (1, 5, 10):
                    label = f"{tier}-browse-first-c{workers}"
                    report["scenarios"][label] = measure(args.iterations, workers, lambda _: page(table))
                report["scenarios"][f"{tier}-filtered"] = measure(
                    args.iterations, 1, lambda _: page(table, filters=[{"column":"status","operator":"eq","value":"paid"}]))
                sql = f"SELECT id, status FROM {SCHEMA}.{table} WHERE id > {TIERS[tier] - 1000} ORDER BY id LIMIT 100"
                report["scenarios"][f"{tier}-raw-deep"] = measure(args.iterations, 1, lambda _: raw(client, conn, sql))
            report["scenarios"]["large-cell-browse"] = measure(args.iterations, 1, lambda _: page("bench_large_cells"))
            report["transfers"] = transfers(client, conn)
            report["recovery"] = recover_query(client, conn)
            report["browser"] = browser(address, conn, args.artifacts)
            soak_start = time.monotonic()
            counts = [0] * 5
            def soak(i):
                while time.monotonic() - soak_start < args.soak_seconds:
                    page("bench_events_1m")
                    counts[i] += 1
                    time.sleep(.05)
            with ThreadPoolExecutor(max_workers=len(counts)) as pool:
                list(pool.map(soak, range(len(counts))))
            report["soak"] = {"seconds": args.soak_seconds, "completed_by_worker": counts}
            report["diagnostics"] = client.json("/api/v1/diagnostics")
        finally:
            stop.set()
            thread.join()
            args.artifacts.joinpath("workload.json").write_text(json.dumps(report, indent=2))
    print(f"Phase 7 workload written to {args.artifacts / 'workload.json'}")


if __name__ == "__main__":
    main()
