#!/usr/bin/env python3
"""Headless Chromium verification for DB Manager Phase 2 auth, connections, and lazy explorer."""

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
    tables_requests: list[str] = []
    expect_unauth_me_401 = False
    stage = "init"

    with sync_playwright() as p:
        browser = p.chromium.launch(headless=True)
        context = browser.new_context(viewport={"width": 1440, "height": 900})
        page = context.new_page()

        def on_console(msg):
            if msg.type != "error":
                return
            if expect_unauth_me_401 and "status of 401" in msg.text:
                return
            console_errors.append(f"[stage={stage} url={page.url}] {msg.text}")

        page.on("console", on_console)
        page.on("pageerror", lambda err: page_errors.append(f"[stage={stage} url={page.url}] {err}"))
        page.on(
            "requestfailed",
            lambda req: failed_requests.append(
                f"[stage={stage} url={page.url}] {req.method} {req.url}: {req.failure}"
            ),
        )

        def on_response(resp):
            url = resp.url
            if "/tables?" in url:
                tables_requests.append(url)
            if not url.startswith(base_url) and not url.startswith("data:") and not url.startswith("blob:"):
                external_requests.append(f"[stage={stage} url={page.url}] {resp.status} {url}")
            if resp.status >= 400:
                if expect_unauth_me_401 and resp.status == 401 and url.endswith("/api/v1/auth/me"):
                    return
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

        # 1. First-run setup screen & self-hosted font check
        stage = "setup"
        page.goto(f"{base_url}/", wait_until="networkidle")
        page.get_by_role("heading", level=1, name="Initial administrator setup").wait_for()
        assert_no_overflow(page, "setup desktop")

        font_info = page.evaluate(
            """async () => {
                await document.fonts.ready;
                const families = new Set();
                for (const f of document.fonts) {
                    if (f.status === 'loaded') families.add(f.family.replace(/["']/g, ''));
                }
                return Array.from(families);
            }"""
        )
        if not any("IBM Plex Sans" in f for f in font_info):
            raise AssertionError(f"Expected self-hosted IBM Plex Sans on setup page, got {font_info}")

        if shot_dir:
            page.screenshot(path=str(shot_dir / "01-setup-desktop-light.png"), full_page=False)

        page.get_by_label("Bootstrap secret").fill(args.bootstrap_secret)
        page.get_by_label("Username").fill("admin")
        page.get_by_label("Display name").fill("Ops Admin")
        page.get_by_label("Password").fill("phase2-admin-strong-pass")
        page.get_by_role("button", name="Create administrator account").click()

        page.get_by_role("heading", level=1, name="Database workspace").wait_for()
        page.get_by_role("banner").get_by_text("Ready", exact=True).wait_for()

        workspace_fonts = page.evaluate(
            """async () => {
                await document.fonts.ready;
                const families = new Set();
                for (const f of document.fonts) {
                    if (f.status === 'loaded') families.add(f.family.replace(/["']/g, ''));
                }
                return Array.from(families);
            }"""
        )
        if not any("IBM Plex Sans" in f for f in workspace_fonts) or not any("JetBrains Mono" in f for f in workspace_fonts):
            raise AssertionError(f"Expected self-hosted IBM Plex Sans & JetBrains Mono on workspace, got {workspace_fonts}")

        # 2. Create MySQL 8.4 & MariaDB 11.4 connection profiles and test both
        stage = "create_connections"
        page.get_by_role("tab", name="Connections").click()
        page.get_by_role("heading", level=1, name="Connections").wait_for()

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

        # Ensure saved DB password is not leaked into page text
        body_text = page.locator("body").inner_text()
        if "dev-only-viewer-pass" in body_text:
            raise AssertionError("Database password appeared in rendered DOM")

        stage = "test_connections"
        mysql_card = page.locator("section").filter(has=page.get_by_role("heading", level=2, name="mysql-sandbox"))
        maria_card = page.locator("section").filter(has=page.get_by_role("heading", level=2, name="mariadb-sandbox"))

        mysql_card.get_by_role("button", name="Test connection").click()
        mysql_card.get_by_text("Connected cleanly").wait_for()

        maria_card.get_by_role("button", name="Test connection").click()
        maria_card.get_by_text("Connected cleanly").wait_for()

        if shot_dir:
            page.screenshot(path=str(shot_dir / "02-connections-desktop-light.png"), full_page=False)

        # Verify lazy schema explorer: selecting MySQL must load schemas ONLY, NOT /tables until expanded
        stage = "explorer_mysql"
        tables_before_expand = len(tables_requests)
        explore_btn = mysql_card.get_by_role("button", name="Explore schemas")
        if explore_btn.count() > 0:
            explore_btn.click()
        mysql_card.get_by_role("button", name="Active in explorer").wait_for()
        aside = page.get_by_label("Workspace explorer")
        schema_btn = aside.get_by_role("button", name="dbmanager_sandbox")
        schema_btn.wait_for()
        page.wait_for_timeout(150)
        if len(tables_requests) != tables_before_expand:
            raise AssertionError(f"/tables fetched eagerly before schema expansion: {tables_requests}")

        # 3. Expand dbmanager_sandbox lazily -> inspect order_items, spaced identifier, and view
        schema_btn.click()
        aside.get_by_role("link", name="order_items").wait_for()
        if len(tables_requests) <= tables_before_expand:
            raise AssertionError("Expanding schema did not fetch /tables")

        aside.get_by_role("link", name="order_items").click()
        page.locator("#main-content h1", has_text="dbmanager_sandbox.order_items").wait_for()
        structure_btn = page.get_by_role("button", name="Structure", exact=True)
        if structure_btn.count() > 0:
            structure_btn.click()
        page.get_by_text("Estimated", exact=True).wait_for()
        page.get_by_text("order_id, line_no", exact=True).wait_for()
        page.get_by_text("fk_order_items_order", exact=True).wait_for()
        order_items_url = page.url

        if shot_dir:
            page.screenshot(path=str(shot_dir / "03-table-structure-desktop-light.png"), full_page=False)

        # Spaced identifier table & SQL view
        aside.get_by_role("link", name="audit log 2026").click()
        page.locator("#main-content h1", has_text="dbmanager_sandbox.audit log 2026").wait_for()
        spaced_url = page.url

        aside.get_by_role("link", name="active_customer_orders").click()
        page.locator("#main-content h1", has_text="dbmanager_sandbox.active_customer_orders").wait_for()
        page.get_by_text("View", exact=True).wait_for()

        # Switch explorer selector to MariaDB and verify tables load
        stage = "explorer_mariadb"
        page.locator("#desktop-explorer-connection").select_option(label="mariadb-sandbox (mariadb)")
        maria_schema_btn = aside.get_by_role("button", name="dbmanager_sandbox")
        maria_schema_btn.wait_for()
        maria_schema_btn.click()
        aside.get_by_role("link", name="customers").wait_for()
        aside.get_by_role("link", name="customers").click()
        page.locator("#main-content h1", has_text="dbmanager_sandbox.customers").wait_for()
        page.wait_for_load_state("networkidle")

        # 4. Layout & viewport sweep across Desktop/Tablet/Mobile in Dark and Light modes
        routes = [
            "/",
            "/connections",
            urllib.parse.urlparse(order_items_url).path,
            urllib.parse.urlparse(spaced_url).path,
            "/sql",
            "/jobs",
            "/settings",
            "/unknown-view",
        ]

        stage = "dark_connections"
        page.get_by_role("button", name="Switch to dark theme").click()
        page.wait_for_load_state("networkidle")
        page.goto(f"{base_url}/connections", wait_until="networkidle")
        page.get_by_role("heading", level=1, name="Connections").wait_for()
        page.get_by_role("banner").get_by_text("Ready", exact=True).wait_for()
        page.wait_for_load_state("networkidle")
        if shot_dir:
            page.screenshot(path=str(shot_dir / "04-connections-desktop-dark.png"), full_page=False)

        stage = "viewport_sweep"
        for theme_name in ("dark", "light"):
            if theme_name == "light":
                page.get_by_role("button", name="Switch to light theme").click()
            for vp_name, w, h in VIEWPORTS:
                page.set_viewport_size({"width": w, "height": h})
                for route in routes:
                    stage = f"viewport_sweep:{theme_name}:{vp_name}:{route}"
                    page.goto(f"{base_url}{route}", wait_until="networkidle")
                    page.locator("#main-content h1").wait_for()
                    page.get_by_role("banner").get_by_text("Ready", exact=True).wait_for()
                    page.wait_for_load_state("networkidle")
                    assert_no_overflow(page, f"{theme_name} {vp_name} ({w}x{h}) {route}")
                    violations = page.evaluate("() => window.__cspViolations || []")
                    if violations:
                        csp_violations.extend(violations)

        # Mobile 320px screenshot on order_items
        stage = "mobile_320"
        page.set_viewport_size({"width": 320, "height": 640})
        page.goto(order_items_url, wait_until="networkidle")
        page.locator("#main-content h1", has_text="dbmanager_sandbox.order_items").wait_for()
        page.get_by_role("banner").get_by_text("Ready", exact=True).wait_for()
        page.wait_for_load_state("networkidle")
        if shot_dir:
            page.screenshot(path=str(shot_dir / "05-table-structure-mobile-320.png"), full_page=False)

        # 5. Sign out -> cold reload logged-out auth gate -> Sign back in
        stage = "sign_out"
        page.set_viewport_size({"width": 1440, "height": 900})
        page.wait_for_load_state("networkidle")
        page.get_by_role("button", name="Sign out").click()
        page.get_by_role("heading", level=1, name="Sign in to DB Manager").wait_for()
        page.wait_for_load_state("networkidle")
        if shot_dir:
            page.screenshot(path=str(shot_dir / "06-login-desktop-light.png"), full_page=False)

        stage = "reload_logged_out"
        expect_unauth_me_401 = True
        page.reload(wait_until="networkidle")
        page.get_by_role("heading", level=1, name="Sign in to DB Manager").wait_for()
        expect_unauth_me_401 = False

        stage = "sign_in"
        page.get_by_label("Username").fill("admin")
        page.get_by_label("Password").fill("phase2-admin-strong-pass")
        page.get_by_role("button", name="Sign in").click()
        page.get_by_role("heading", level=1, name="Database workspace").wait_for()
        page.get_by_role("banner").get_by_text("Ready", exact=True).wait_for()
        page.get_by_label("Workspace explorer").get_by_role("button", name="dbmanager_sandbox").wait_for()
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
        f"Playwright Phase 2 verification PASSED: setup -> MySQL & MariaDB CRUD/diagnostics -> lazy explorer -> "
        f"{len(routes)} routes x {len(VIEWPORTS)} viewports x 2 themes -> sign out/in, "
        "0 console errors, 0 page errors, 0 unexpected HTTP errors, 0 external requests, 0 CSP violations."
    )
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
