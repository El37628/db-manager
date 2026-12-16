#!/usr/bin/env python3
"""Headless Chromium verification for DB Manager Phase 3 virtualized table browser & CSP compliance."""

from __future__ import annotations

import argparse
import sys
import urllib.parse
from pathlib import Path
from playwright.sync_api import sync_playwright

VIEWPORTS = [
    ("desktop", 1440, 900),
    ("tablet", 768, 900),
    ("mobile", 320, 640),
]


def assert_no_overflow(page, label: str) -> None:
    metrics = page.evaluate(
        """() => ({
            scrollWidth: document.documentElement.scrollWidth,
            innerWidth: window.innerWidth,
            bodyScrollWidth: document.body.scrollWidth
        })"""
    )
    if metrics["scrollWidth"] > metrics["innerWidth"] or metrics["bodyScrollWidth"] > metrics["innerWidth"]:
        raise AssertionError(f"Horizontal overflow at {label}: {metrics}")


def create_connection(
    page,
    *,
    name: str,
    dialect: str,
    host: str,
    port: int,
    database: str,
    username: str,
    password: str,
) -> None:
    page.get_by_role("button", name="Add connection").click()
    dialog = page.get_by_role("dialog", name="Add database connection")
    dialog.wait_for()

    dialog.get_by_label("Profile name").fill(name)
    dialog.get_by_label("Dialect").select_option(dialect)
    dialog.get_by_label("Host").fill(host)
    dialog.get_by_label("Port").fill(str(port))
    dialog.get_by_label("Default database").fill(database)
    dialog.get_by_label("TLS verification").select_option("preferred")
    dialog.get_by_label("Database username").fill(username)
    dialog.get_by_label("Database password (optional)").fill(password)
    dialog.get_by_role("button", name="Create connection").click()
    dialog.wait_for(state="detached")
    page.get_by_role("heading", level=2, name=name).wait_for()


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--base-url", default="http://127.0.0.1:18080")
    parser.add_argument("--bootstrap-secret", required=True)
    parser.add_argument("--mysql-port", type=int, default=13306)
    parser.add_argument("--mariadb-port", type=int, default=13307)
    parser.add_argument("--screenshot-dir", default="")
    args = parser.parse_args()

    base_url = args.base_url.rstrip("/")
    shot_dir = Path(args.screenshot_dir) if args.screenshot_dir else None
    if shot_dir:
        shot_dir.mkdir(parents=True, exist_ok=True)

    console_errors: list[str] = []
    page_errors: list[str] = []
    failed_requests: list[str] = []
    external_requests: list[str] = []
    csp_violations: list[str] = []
    count_requests: list[str] = []
    cell_requests: list[str] = []
    stage = "init"

    with sync_playwright() as p:
        browser = p.chromium.launch(headless=True)
        context = browser.new_context(viewport={"width": 1440, "height": 900})
        page = context.new_page()

        page.on(
            "console",
            lambda msg: console_errors.append(f"[stage={stage} url={page.url}] {msg.text}")
            if msg.type == "error"
            else None,
        )
        page.on("pageerror", lambda err: page_errors.append(f"[stage={stage} url={page.url}] {err}"))
        page.on(
            "requestfailed",
            lambda req: failed_requests.append(
                f"[stage={stage} url={page.url}] {req.method} {req.url}: {req.failure}"
            ),
        )

        def on_response(resp):
            url = resp.url
            if url.endswith("/browse/count"):
                count_requests.append(url)
            if url.endswith("/browse/cell"):
                cell_requests.append(url)
            if not url.startswith(base_url) and not url.startswith("data:") and not url.startswith("blob:"):
                external_requests.append(f"[stage={stage}] {resp.status} {url}")
            if resp.status >= 400:
                failed_requests.append(f"[stage={stage} url={page.url}] HTTP {resp.status} {url}")

        page.on("response", on_response)
        page.add_init_script(
            """
            window.__cspViolations = [];
            document.addEventListener('securitypolicyviolation', (e) => {
              window.__cspViolations.push({
                directive: e.violatedDirective,
                blockedURI: e.blockedURI,
                effectiveDirective: e.effectiveDirective
              });
            });
            """
        )

        # 1. Bootstrap & register MySQL + MariaDB profiles
        stage = "setup"
        page.goto(f"{base_url}/", wait_until="networkidle")
        page.get_by_role("heading", level=1, name="Initial administrator setup").wait_for()
        page.get_by_label("Bootstrap secret").fill(args.bootstrap_secret)
        page.get_by_label("Username").fill("admin")
        page.get_by_label("Display name").fill("Phase 3 Admin")
        page.get_by_label("Password").fill("phase3-admin-strong-pass")
        page.get_by_role("button", name="Create administrator account").click()
        page.get_by_role("heading", level=1, name="Database workspace").wait_for()

        stage = "connections"
        page.get_by_role("tab", name="Connections").click()
        create_connection(
            page,
            name="mysql-sandbox",
            dialect="mysql",
            host="127.0.0.1",
            port=args.mysql_port,
            database="dbmanager_sandbox",
            username="dbm_viewer",
            password="dev-only-viewer-pass",
        )
        create_connection(
            page,
            name="mariadb-sandbox",
            dialect="mariadb",
            host="127.0.0.1",
            port=args.mariadb_port,
            database="dbmanager_sandbox",
            username="dbm_viewer",
            password="dev-only-viewer-pass",
        )

        # Select MySQL in explorer
        mysql_card = page.locator("section").filter(has=page.get_by_role("heading", level=2, name="mysql-sandbox"))
        explore_btn = mysql_card.get_by_role("button", name="Explore schemas")
        if explore_btn.count() > 0:
            explore_btn.click()
        aside = page.get_by_label("Workspace explorer")
        schema_btn = aside.get_by_role("button", name="dbmanager_sandbox")
        schema_btn.wait_for()
        schema_btn.click()

        # 2. Browse edge_data_types: verify lossless types, zero automatic count, and lazy full-cell read
        stage = "browse_edge_types"
        aside.get_by_role("link", name="edge_data_types").click()
        page.locator("#main-content h1", has_text="dbmanager_sandbox.edge_data_types").wait_for()
        page.get_by_text("18446744073709551615").wait_for()
        page.get_by_text("NULL", exact=True).first.wait_for()
        page.get_by_text("(empty)", exact=True).first.wait_for()
        page.get_by_text("Binary · 7 B", exact=True).wait_for()
        page.get_by_text("Truncated", exact=True).first.wait_for()
        page.get_by_text("Keyset (indexed)", exact=True).wait_for()
        page.wait_for_load_state("networkidle")

        if len(count_requests) != 0:
            raise AssertionError(f"Expected 0 automatic count requests before click, got {count_requests}")
        if len(cell_requests) != 0:
            raise AssertionError(f"Expected 0 cell requests before cell inspection, got {cell_requests}")

        if shot_dir:
            page.screenshot(path=str(shot_dir / "01-browse-desktop-light.png"), full_page=False)

        # Click truncated cell -> lazy full-cell read modal
        stage = "cell_inspector"
        page.get_by_role("button", name="large_text row 1").click()
        cell_dlg = page.get_by_role("dialog", name="Cell detail — large_text")
        cell_dlg.wait_for()
        cell_dlg.get_by_text("A" * 64).wait_for()
        page.wait_for_load_state("networkidle")
        if len(cell_requests) != 1:
            raise AssertionError(f"Expected 1 lazy /browse/cell call, got {cell_requests}")
        if shot_dir:
            page.screenshot(path=str(shot_dir / "02-browse-cell-inspector.png"), full_page=False)
        cell_dlg.get_by_role("button", name="Close", exact=True).click()
        cell_dlg.wait_for(state="detached")

        # 3. Filter builder & column sort & opt-in exact count
        stage = "filter_and_count"
        page.get_by_role("button", name="Add filter", exact=True).click()
        page.get_by_label("Filter 1 column").select_option("nullable_note")
        page.get_by_label("Filter 1 operator").select_option("contains")
        page.get_by_label("Filter 1 value").fill("100% ready_")
        page.get_by_role("button", name="Apply filters", exact=True).click()
        page.get_by_text("row-two-beta").wait_for()
        page.get_by_role("button", name="Clear filters", exact=True).click()
        page.get_by_text("18446744073709551615").wait_for()

        page.get_by_role("button", name="Sort by id", exact=True).click()
        page.wait_for_load_state("networkidle")
        page.get_by_role("button", name="Count exact rows", exact=True).click()
        page.get_by_text("Exact: 4 rows", exact=False).wait_for()
        if len(count_requests) != 1:
            raise AssertionError(f"Expected 1 explicit /browse/count call, got {count_requests}")

        # Toggle Data <-> Structure smoothly
        page.get_by_role("button", name="Structure", exact=True).click()
        page.get_by_text("Indexes & keys").wait_for()
        page.get_by_role("button", name="Data", exact=True).click()
        page.get_by_text("18446744073709551615").wait_for()
        edge_url = page.url

        # 4. Paginate benchmarked 100k table if seeded + keyless offset fallback table
        stage = "pagination_100k_and_keyless"
        bench_link = aside.get_by_role("link", name="bench_events_100k", exact=True)
        if bench_link.count() > 0:
            bench_link.click()
            page.locator("#main-content h1", has_text="dbmanager_sandbox.bench_events_100k").wait_for()
            page.get_by_text("synth-1", exact=True).wait_for()
            page.get_by_role("button", name="Next", exact=True).click()
            page.get_by_text("synth-101", exact=True).wait_for()
            page.get_by_role("button", name="Previous", exact=True).click()
            page.get_by_text("synth-1", exact=True).wait_for()
            page.wait_for_load_state("networkidle")

        aside.get_by_role("link", name="keyless_events").click()
        page.locator("#main-content h1", has_text="dbmanager_sandbox.keyless_events").wait_for()
        page.get_by_text("Offset fallback", exact=True).wait_for()
        page.get_by_text("No non-nullable primary or unique key", exact=False).wait_for()
        page.wait_for_load_state("networkidle")

        # Verify dynamic tab reuse + tab close
        aside.get_by_role("link", name="edge_data_types").click()
        edge_tabs = page.get_by_role("tab", name="dbmanager_sandbox.edge_data_types")
        if edge_tabs.count() != 1:
            raise AssertionError(f"Expected single reused table tab, got {edge_tabs.count()}")
        page.get_by_role("button", name="Close dbmanager_sandbox.keyless_events tab").click()
        if page.get_by_role("tab", name="dbmanager_sandbox.keyless_events").count() != 0:
            raise AssertionError("Closed table tab remained in tablist")

        # 5. Dark mode + multi-viewport overflow + strict CSP validation
        stage = "dark_browse"
        page.get_by_role("button", name="Switch to dark theme").click()
        page.wait_for_load_state("networkidle")
        if shot_dir:
            page.screenshot(path=str(shot_dir / "03-browse-desktop-dark.png"), full_page=False)

        for theme_name in ("dark", "light"):
            if theme_name == "light":
                page.get_by_role("button", name="Switch to light theme").click()
            for vp_name, w, h in VIEWPORTS:
                stage = f"viewport:{theme_name}:{vp_name}"
                page.set_viewport_size({"width": w, "height": h})
                for target_url in (edge_url, f"{edge_url}?view=structure"):
                    page.goto(target_url, wait_until="networkidle")
                    page.locator("#main-content h1").wait_for()
                    page.get_by_role("banner").get_by_text("Ready", exact=True).wait_for()
                    page.wait_for_load_state("networkidle")
                    assert_no_overflow(page, f"{theme_name} {vp_name} ({w}x{h}) {target_url}")
                    violations = page.evaluate("() => window.__cspViolations || []")
                    if violations:
                        csp_violations.extend(violations)

        # Capture mobile 320px browse screenshot
        stage = "mobile_320"
        page.set_viewport_size({"width": 320, "height": 640})
        page.goto(edge_url, wait_until="networkidle")
        page.locator("#main-content h1", has_text="dbmanager_sandbox.edge_data_types").wait_for()
        page.wait_for_load_state("networkidle")
        if shot_dir:
            page.screenshot(path=str(shot_dir / "04-browse-mobile-320.png"), full_page=False)

        # MariaDB browse smoke check
        stage = "mariadb_browse"
        page.set_viewport_size({"width": 1440, "height": 900})
        page.locator("#desktop-explorer-connection").select_option(label="mariadb-sandbox (mariadb)")
        maria_schema = aside.get_by_role("button", name="dbmanager_sandbox")
        maria_schema.wait_for()
        maria_schema.click()
        aside.get_by_role("link", name="edge_data_types").click()
        page.get_by_text("18446744073709551615").wait_for()
        page.wait_for_load_state("networkidle")

        browser.close()

    if console_errors or page_errors or failed_requests or external_requests or csp_violations:
        print("Console errors:", console_errors, file=sys.stderr)
        print("Page errors:", page_errors, file=sys.stderr)
        print("Failed requests:", failed_requests, file=sys.stderr)
        print("External requests:", external_requests, file=sys.stderr)
        print("CSP violations:", csp_violations, file=sys.stderr)
        return 1

    print(
        "Playwright Phase 3 verification PASSED: lossless types, keyset/offset paging, lazy cell detail, "
        "opt-in exact count, dynamic tabs, 320/768/1440px x Light/Dark, 0 console errors, 0 CSP violations."
    )
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
