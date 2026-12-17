#!/usr/bin/env python3
"""Compare completion of equivalent read-only SQL over the tools' local HTTP interfaces."""

from __future__ import annotations

import argparse
from contextlib import contextmanager
import html
import json
from pathlib import Path
import re
import subprocess
import sys
import time
import urllib.parse
from uuid import uuid4

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "db-manager"))
from workload import Client, SCHEMA, raw, measure, server, setup

USER = "dbm_viewer"
PASSWORD = "dev-only-viewer-pass"
TOOLS = {
    "phpmyadmin": ("phpmyadmin:5.2.3", 80),
    "whodb": ("clidey/whodb:0.139.0", 8080),
    "dbgate": ("dbgate/dbgate:7.3.7-alpine", 3000),
}


def docker(*args, timeout=90):
    return subprocess.check_output(["docker", *args], timeout=timeout, text=True, stderr=subprocess.PIPE).strip()


def fixture(container):
    info = json.loads(docker("inspect", container))[0]
    labels = info["Config"]["Labels"]
    project = labels.get("com.docker.compose.project", "")
    assert project.startswith(("db-manager-phase6-", "db-manager-phase7-"))
    assert labels.get("com.docker.compose.service") == "mysql-dev"
    port = info["NetworkSettings"]["Ports"]["3306/tcp"]
    assert len(port) == 1 and port[0]["HostIp"] == "127.0.0.1"
    networks = info["NetworkSettings"]["Networks"]
    assert len(networks) == 1
    return int(port[0]["HostPort"]), next(iter(networks)), info["Name"].lstrip("/")


@contextmanager
def container_for(tool, network, db_host):
    image, internal_port = TOOLS[tool]
    env = {
        "phpmyadmin": {"PMA_HOST": db_host, "PMA_USER": USER, "PMA_PASSWORD": PASSWORD, "PMA_MAXROWS": "100"},
        "whodb": {},
        "dbgate": {
            "LOGIN": "benchmark", "PASSWORD": "disposable-dbgate-benchmark-pass",
            "CONNECTIONS": "bench", "ENGINE_bench": "mysql@dbgate-plugin-mysql",
            "SERVER_bench": db_host, "USER_bench": USER, "PASSWORD_bench": PASSWORD,
            "DATABASE_bench": SCHEMA, "READONLY_bench": "1",
        },
    }[tool]
    extra = [part for key, value in env.items() for part in ("-e", f"{key}={value}")]
    name = "db-manager-comparator-" + uuid4().hex[:12]
    try:
        docker("run", "--name", name, "-d", "--network", network, "--cpus", "1",
               "--memory", "512m", "-p", f"127.0.0.1::{internal_port}", *extra, image, timeout=300)
        binding = docker("port", name, f"{internal_port}/tcp")
        assert re.fullmatch(r"127\.0\.0\.1:\d+", binding), binding
        address = "http://" + binding
        until = time.monotonic() + 60
        while True:
            try:
                with Client(address).request("/") as response:
                    response.read()
                break
            except OSError:
                if time.monotonic() >= until:
                    raise
                time.sleep(.5)
        yield address, docker("inspect", "--format", "{{.Image}}", name)
    finally:
        subprocess.run(["docker", "rm", "-f", "-v", name], timeout=30,
                       check=False, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)


def php_query(address):
    client = Client(address)
    route = "/index.php?route=/database/sql&db=" + SCHEMA
    with client.request(route) as response:
        doc = response.read().decode()
    token = re.search(r'name="token"\s+value="([^"]+)"', doc)
    assert token, "phpMyAdmin did not provide a form token"
    def run(sql):
        data = urllib.parse.urlencode({
            "db": SCHEMA, "table": "", "token": html.unescape(token[1]), "sql_query": sql,
            "max_rows": 100, "pos": 0, "ajax_request": "true",
        }).encode()
        with client.request("/index.php?route=/sql", data, "application/x-www-form-urlencoded") as response:
            doc = response.read()
        return doc
    return run


def whodb_query(address, host):
    client = Client(address)
    def graphql(query, variables=None):
        envelope = client.json("/api/query", {"query": query, "variables": variables or {}})
        if envelope.get("errors"):
            raise RuntimeError(str(envelope["errors"][0]["message"]))
        return envelope["data"]
    source = next(item["Id"] for item in graphql("{SourceTypes{Id}}")["SourceTypes"]
                  if item["Id"].lower() == "mysql")
    values = [{"Key": key, "Value": value} for key, value in (
        ("Hostname", host), ("Port", "3306"), ("Username", USER), ("Password", PASSWORD), ("Database", SCHEMA)
    )]
    status = graphql("mutation Login($input: SourceLoginInput!) {LoginSource(credentials:$input){Status}}",
                     {"input": {"SourceType": source, "Values": values}})
    assert status["LoginSource"]["Status"]
    client.csrf = next(cookie.value for cookie in client.cookies if cookie.name == "whodb_csrf")
    def run(sql):
        result = graphql("query Run($sql:String!){RunSourceQuery(query:$sql){Rows}}", {"sql": sql})
        return json.dumps(result["RunSourceQuery"]["Rows"]).encode()
    return run


def dbgate_query(address):
    client = Client(address)
    auth = client.json("/auth/login", {"amoid": "logins", "login": "benchmark",
                                       "password": "disposable-dbgate-benchmark-pass"})
    client.token = auth["accessToken"]
    def run(sql):
        result = client.json("/database-connections/query-data", {"conid": "bench", "database": SCHEMA, "sql": sql})
        return json.dumps(result).encode()
    return run


def benchmark(factory, iterations):
    records = {}
    for label, start in [("first-indexed", 0), ("deep-indexed", 950_000)]:
        sql = f"SELECT CONCAT('dbm-fixture-', id) AS fixture, status, amount_cents FROM {SCHEMA}.bench_events_1m WHERE id > {start} ORDER BY id LIMIT 100"
        expected = list(range(start+1, start+101))
        def validate(run):
            body = run(sql)
            got = list(dict.fromkeys(int(value) for value in re.findall(rb"dbm-fixture-(\d+)", body)))
            assert got == expected, f"{label}: expected 100 ordered identifiers, got {len(got)} ({got[:3]})"
            return len(body)
        cold_session = factory()
        at = time.perf_counter()
        validate(cold_session)
        cold = (time.perf_counter() - at) * 1000
        cases = {"cold_first_request_ms": cold, "query": sql, "rows": 100}
        for concurrency in (1, 5):
            sessions = [factory() for _ in range(concurrency)]
            for session in sessions:
                validate(session)
            # Each executor thread checks out its own session for the entire request.
            from queue import SimpleQueue
            pool = SimpleQueue()
            for session in sessions:
                pool.put(session)
            def run(_):
                session = pool.get()
                try:
                    return validate(session)
                finally:
                    pool.put(session)
            cases[f"concurrency_{concurrency}"] = measure(iterations, concurrency, run)
        records[label] = cases
    return records


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--mysql-container", required=True)
    parser.add_argument("--app-binary", required=True)
    parser.add_argument("--output", type=Path, required=True)
    parser.add_argument("--iterations", type=int, default=30)
    args = parser.parse_args()
    args.output.parent.mkdir(parents=True, exist_ok=True)
    port, network, db_host = fixture(args.mysql_container)
    reports = {}
    def record(tool, run):
        try:
            reports[tool] = {"status": "passed", **run()}
        except (OSError, ValueError, KeyError, StopIteration, RuntimeError, AssertionError, subprocess.SubprocessError) as exc:
            detail = (exc.stderr or "")[-1000:] if isinstance(exc, subprocess.CalledProcessError) else ""
            reports[tool] = {"status": "blocked", "reason": type(exc).__name__ + ": " + (detail or str(exc)).replace(PASSWORD, "[redacted]").replace("disposable-dbgate-benchmark-pass", "[redacted]")}
        args.output.write_text(json.dumps(reports, indent=2))
        print(tool, reports[tool]["status"], reports[tool].get("reason", ""), flush=True)

    def run_dbm():
        with server(args.app_binary, port, gomaxprocs=1) as (_, address, _):
            client, conn = setup(address, port)
            def factory():
                own = Client(address)
                own.csrf = client.csrf
                for cookie in client.cookies:
                    own.cookies.set_cookie(cookie)
                def query(sql):
                    rows, _ = raw(own, conn, sql)
                    return json.dumps(rows).encode()
                return query
            return {"version": client.json("/api/v1/health")["version"], "scenarios": benchmark(factory, args.iterations)}
    record("db-manager", run_dbm)
    for tool in TOOLS:
        def compare():
            with container_for(tool, network, db_host) as (address, digest):
                factory = {"phpmyadmin": lambda: php_query(address), "whodb": lambda: whodb_query(address, db_host),
                           "dbgate": lambda: dbgate_query(address)}[tool]
                return {"image": TOOLS[tool][0], "image_id": digest, "scenarios": benchmark(factory, args.iterations)}
        record(tool, compare)
    return 0 if all(item["status"] == "passed" for item in reports.values()) else 1


if __name__ == "__main__":
    sys.exit(main())
