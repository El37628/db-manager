#!/usr/bin/env python3
"""Headless Chromium Playwright E2E gate for Phase 4 SQL workspace & streaming."""

from __future__ import annotations

import argparse
from pathlib import Path
import sys
from playwright.sync_api import sync_playwright

VIEWPORTS = [
    ("desktop", 1440, 900),
    ("tablet", 768, 900),
    ("mobile", 320, 640),
]


def assert_no_overflow(page, label: str) -> None:
    metrics = page.evaluate(
        """() => {
            const doc = document.documentElement;
            const body = document.body;
            return {
                docOverflow: doc.scrollWidth - doc.clientWidth,
                bodyOverflow: body.scrollWidth - doc.clientWidth,
                docScrollWidth: doc.scrollWidth,
                clientWidth: doc.clientWidth
            };
        }"""
    )
    if metrics["docOverflow"] > 1 or metrics["bodyOverflow"] > 1:
        raise AssertionError(f"Horizontal overflow on {label}: {metrics}")


def create_connection(page, *, name: str, dialect: str, host: str, port: int, database: str, username: str, password: str) -> None:
    page.get_by_role("button", name="Add connection", exact=True).click()
    dlg = page.get_by_role("dialog", name="Add database connection")
    dlg.wait_for()
    dlg.get_by_label("Profile name").fill(name)
    dlg.get_by_label("Dialect").select_option(dialect)
    dlg.get_by_label("Host").fill(host)
    dlg.get_by_label("Port").fill(str(port))
    dlg.get_by_label("Default database").fill(database)
    dlg.get_by_label("TLS verification").select_option("preferred")
    dlg.get_by_label("Database username").fill(username)
    dlg.get_by_label("Database password (optional)").fill(password)
    dlg.get_by_role("button", name="Create connection", exact=True).click()
    dlg.wait_for(state="detached")
    page.get_by_role("heading", level=2, name=name).wait_for()


def set_sql_editor(page, sql: str) -> None:
    ta = page.get_by_label("SQL query editor")
    ta.wait_for()
    ta.fill(sql)


def main() -> int:
    parser = argparse.ArgumentParser(description="Verify DB Manager Phase 4 UI")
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
    expect_rejected_query_403 = False
    stage = "init"

    with sync_playwright() as p:
        browser = p.chromium.launch(headless=True)
        context = browser.new_context(viewport={"width": 1440, "height": 900})
        page = context.new_page()

        def on_console(msg):
            if msg.type != "error":
                return
            if expect_rejected_query_403 and ("status of 403" in msg.text or "status of 422" in msg.text):
                return
            console_errors.append(f"[stage={stage} url={page.url}] {msg.text}")

        page.on("console", on_console)
        page.on("pageerror", lambda err: page_errors.append(f"[stage={stage} url={page.url}] {err}"))
        def on_requestfailed(req):
            failure = req.failure or ""
            # Chromium emits a spurious CDP net::ERR_ABORTED on HTTP/1.1 chunked fetch streams
            # carrying Cache-Control: no-store even after delivering status 200 and EOF cleanly.
            if "net::ERR_ABORTED" in failure and req.url.endswith("/stream"):
                resp = req.response()
                if stage == "cancel_sleep" or (resp is not None and resp.status == 200):
                    return
            failed_requests.append(
                f"[stage={stage} url={page.url}] {req.method} {req.url}: {failure}"
            )

        page.on("requestfailed", on_requestfailed)

        def on_response(resp):
            url = resp.url
            if not url.startswith(base_url) and not url.startswith("data:") and not url.startswith("blob:"):
                external_requests.append(f"[stage={stage}] {resp.status} {url}")
            if resp.status >= 400:
                if expect_rejected_query_403 and url.endswith("/queries") and resp.status in (403, 422):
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

        # 1. Setup & add MySQL + MariaDB profiles
        stage = "setup"
        page.goto(f"{base_url}/", wait_until="networkidle")
        page.get_by_role("heading", level=1, name="Initial administrator setup").wait_for()
        page.get_by_label("Bootstrap secret").fill(args.bootstrap_secret)
        page.get_by_label("Username").fill("admin")
        page.get_by_label("Display name").fill("Phase 4 Admin")
        page.get_by_label("Password").fill("phase4-admin-strong-pass")
        page.get_by_role("button", name="Create administrator account").click()
        page.get_by_role("heading", level=1, name="Database workspace").wait_for()

        # Assert SqlCodeEditorImpl lazy chunk has NOT been fetched on non-SQL route.
        pre_sql_resources = page.evaluate(
            "() => performance.getEntriesByType('resource').map(r => r.name)"
        )
        if any("sqlcodeeditor" in r.lower() for r in pre_sql_resources):
            raise AssertionError(
                f"Expected SqlCodeEditorImpl to lazy-load only on /sql, found preloaded: {pre_sql_resources}"
            )

        stage = "connections"
        page.get_by_role("tab", name="Connections", exact=True).click()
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

        # 2. Open SQL workspace & confirm CSP-native SQL editor lazy-loaded with 0 CSP violations
        stage = "open_sql"
        page.get_by_role("tab", name="SQL", exact=True).click()
        page.get_by_role("heading", level=1, name="SQL workspace").wait_for()
        page.locator("[data-testid='sql-code-editor']").wait_for()
        page.get_by_label("SQL query editor").wait_for()
        page.get_by_text("Read-only mode", exact=True).wait_for()
        page.wait_for_load_state("networkidle")

        csp_after_editor = page.evaluate("() => window.__cspViolations || []")
        if csp_after_editor:
            csp_violations.extend(csp_after_editor)

        # Verify bounded Ctrl+Space autocomplete opens using cached schemas and closes on Escape
        stage = "autocomplete"
        set_sql_editor(page, "SELECT * FROM dbm")
        page.get_by_label("SQL query editor").focus()
        page.keyboard.press("Control+Space")
        listbox = page.get_by_role("listbox", name="SQL completions")
        listbox.wait_for()
        listbox.get_by_role("option", name="dbmanager_sandbox").wait_for()
        page.keyboard.press("Escape")
        listbox.wait_for(state="detached")

        # 3. Execute CTE + JOIN with duplicate column names + lossless BIGINT
        stage = "cte_query"
        set_sql_editor(
            page,
            "WITH paid AS (SELECT id, customer_id, total_cents FROM orders WHERE status = 'paid')\n"
            "SELECT p.id, p.id, e.u64_val FROM paid p CROSS JOIN edge_data_types e WHERE e.id = 1 ORDER BY p.id ASC;",
        )
        page.get_by_role("button", name="Run query", exact=True).click()
        page.get_by_text("Completed", exact=True).wait_for()
        page.get_by_role("grid").get_by_text("18446744073709551615").first.wait_for()
        page.wait_for_load_state("networkidle")
        if shot_dir:
            page.screenshot(path=str(shot_dir / "01-sql-desktop-light.png"), full_page=False)

        # 4. Selection execution in SQL editor (select line 2 cleanly)
        stage = "selection_exec"
        set_sql_editor(
            page,
            "SELECT 999 AS wrong_val;\n"
            "SELECT 4242 AS selected_val;",
        )
        ta = page.get_by_label("SQL query editor")
        ta.evaluate(
            "(el) => { const idx = el.value.indexOf('SELECT 4242'); el.focus(); el.setSelectionRange(idx, el.value.length); }"
        )
        page.get_by_role("button", name="Run selection", exact=True).click()
        page.get_by_text("Completed", exact=True).wait_for()
        page.get_by_role("grid").get_by_text("4242", exact=True).wait_for()

        # 5. Plain EXPLAIN plan & advisory warning
        stage = "explain"
        set_sql_editor(page, "SELECT * FROM keyless_events WHERE status = 'ok';")
        page.get_by_role("button", name="Explain", exact=True).click()
        page.get_by_text("Query execution plan (EXPLAIN)", exact=True).wait_for()
        page.get_by_text("Full table scan (type=ALL)", exact=False).wait_for()
        page.wait_for_load_state("networkidle")
        if shot_dir:
            page.screenshot(path=str(shot_dir / "02-sql-explain-desktop-light.png"), full_page=False)

        # 6. Write statement rejected explicitly
        stage = "write_rejected"
        expect_rejected_query_403 = True
        set_sql_editor(page, "DELETE FROM orders WHERE id = 1;")
        page.get_by_role("button", name="Run query", exact=True).click()
        page.get_by_text("SQL query error", exact=True).wait_for()
        page.wait_for_load_state("networkidle")
        expect_rejected_query_403 = False

        # 7. Slow query cancellation + dirty draft tab UX
        stage = "cancel_sleep"
        set_sql_editor(page, "SELECT SLEEP(5) AS sluggish;")
        page.get_by_role("button", name="Run query", exact=True).click()
        page.get_by_text("Running stream", exact=True).wait_for()
        page.wait_for_timeout(150)
        page.get_by_role("button", name="Cancel", exact=True).click()
        page.get_by_text("Cancelled", exact=True).wait_for()
        page.wait_for_load_state("networkidle")

        stage = "multi_tab_and_mariadb"
        page.get_by_role("button", name="New tab", exact=True).click()
        set_sql_editor(page, "SELECT VERSION() AS db_ver;")
        page.locator("[aria-label='Unsaved draft']").wait_for()
        page.locator("#sql-connection-select").select_option(label="mariadb-sandbox (mariadb)")
        page.get_by_role("button", name="Run query", exact=True).click()
        page.get_by_text("Completed", exact=True).wait_for()
        page.get_by_role("grid").get_by_text("MariaDB", exact=False).first.wait_for()

        # Verify opt-in history & drafts remain OFF in localStorage
        stored_keys = page.evaluate("() => Object.keys(window.localStorage)")
        if any(k.startswith("dbm.sql.history.") or k.startswith("dbm.sql.drafts.") for k in stored_keys):
            raise AssertionError(f"Expected SQL history/draft persistence off by default, got keys: {stored_keys}")

        page.get_by_role("button", name="Close Query 2 SQL tab").click()

        # 8. Dark theme + responsive viewport checks (320 / 768 / 1440)
        stage = "dark_sql"
        page.get_by_role("button", name="Switch to dark theme").click()
        page.wait_for_load_state("networkidle")
        if shot_dir:
            page.screenshot(path=str(shot_dir / "03-sql-desktop-dark.png"), full_page=False)

        for theme_name in ("dark", "light"):
            if theme_name == "light":
                page.get_by_role("button", name="Switch to light theme").click()
            for vp_name, w, h in VIEWPORTS:
                stage = f"viewport:{theme_name}:{vp_name}"
                page.set_viewport_size({"width": w, "height": h})
                page.goto(f"{base_url}/sql", wait_until="networkidle")
                page.get_by_role("heading", level=1, name="SQL workspace").wait_for()
                page.locator("[data-testid='sql-code-editor']").wait_for()
                page.get_by_label("SQL query editor").wait_for()
                page.wait_for_load_state("networkidle")
                assert_no_overflow(page, f"{theme_name} {vp_name} ({w}x{h}) /sql")
                violations = page.evaluate("() => window.__cspViolations || []")
                if violations:
                    csp_violations.extend(violations)

        stage = "mobile_320"
        page.set_viewport_size({"width": 320, "height": 640})
        page.goto(f"{base_url}/sql", wait_until="networkidle")
        page.locator("[data-testid='sql-code-editor']").wait_for()
        page.get_by_label("SQL query editor").wait_for()
        page.wait_for_load_state("networkidle")
        if shot_dir:
            page.screenshot(path=str(shot_dir / "04-sql-mobile-320.png"), full_page=False)

        browser.close()

    if console_errors or page_errors or failed_requests or external_requests or csp_violations:
        print("Console errors:", console_errors, file=sys.stderr)
        print("Page errors:", page_errors, file=sys.stderr)
        print("Failed requests:", failed_requests, file=sys.stderr)
        print("External requests:", external_requests, file=sys.stderr)
        print("CSP violations:", csp_violations, file=sys.stderr)
        return 1

    print(
        "Playwright Phase 4 verification PASSED: lazy CSP-native SQL editor, Ctrl+Space autocomplete, "
        "MySQL/MariaDB SQL & EXPLAIN, selection run, write rejection, SLEEP cancel, multi-tab drafts, "
        "320/768/1440px x Light/Dark, 0 console errors, 0 CSP violations."
    )
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
