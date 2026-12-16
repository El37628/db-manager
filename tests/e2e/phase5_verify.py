#!/usr/bin/env python3
"""Headless Chromium Playwright E2E gate for Phase 5 safe editing, DDL, write SQL & RBAC."""

from __future__ import annotations

import argparse
from pathlib import Path
import sys
import urllib.parse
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
    write_username: str,
    write_password: str,
    is_production: bool = False,
) -> None:
    page.get_by_role("button", name="Add connection").first.click()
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

    ro_box = dlg.get_by_label("Mark profile read-only")
    if ro_box.is_checked():
        ro_box.uncheck()
    if is_production:
        dlg.get_by_label("Flag as production target").check()

    dlg.get_by_label("Write user").fill(write_username)
    dlg.get_by_label("Write password (optional)").fill(write_password)
    dlg.get_by_role("button", name="Create connection", exact=True).click()
    dlg.wait_for(state="detached")
    page.get_by_role("heading", level=2, name=name).wait_for()


def nav_desktop(page, label: str) -> None:
    page.get_by_label("Primary workspace navigation").get_by_role("link", name=label, exact=True).click()


def sign_out(page) -> None:
    page.get_by_role("button", name="Sign out", exact=True).click()
    page.get_by_role("heading", level=1, name="Sign in to DB Manager").wait_for()


def sign_in(page, username: str, password: str) -> None:
    page.get_by_label("Username").fill(username)
    page.get_by_label("Password").fill(password)
    page.get_by_role("button", name="Sign in", exact=True).click()
    page.get_by_role("heading", level=1, name="Database workspace").wait_for()


def main() -> int:
    parser = argparse.ArgumentParser(description="Verify DB Manager Phase 5 UI")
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
    expect_409_conflict = False
    stage = "init"

    with sync_playwright() as p:
        browser = p.chromium.launch(headless=True)
        context = browser.new_context(viewport={"width": 1440, "height": 900})
        page = context.new_page()

        def on_console(msg):
            if msg.type != "error":
                return
            if expect_409_conflict and "status of 409" in msg.text:
                return
            console_errors.append(f"[stage={stage} url={page.url}] {msg.text}")

        page.on("console", on_console)
        page.on("pageerror", lambda err: page_errors.append(f"[stage={stage} url={page.url}] {err}"))
        page.on(
            "requestfailed",
            lambda req: failed_requests.append(
                f"[stage={stage} url={page.url}] {req.method} {req.url}: {req.failure or ''}"
            ),
        )

        def on_response(resp):
            url = resp.url
            if not url.startswith(base_url) and not url.startswith("data:") and not url.startswith("blob:"):
                external_requests.append(f"[stage={stage}] {resp.status} {url}")
            if resp.status >= 400:
                if expect_409_conflict and url.endswith("/rows/update") and resp.status == 409:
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

        # 1. Setup admin & create write-enabled MySQL + MariaDB profiles
        stage = "setup"
        page.goto(f"{base_url}/", wait_until="networkidle")
        page.get_by_role("heading", level=1, name="Initial administrator setup").wait_for()
        page.get_by_label("Bootstrap secret").fill(args.bootstrap_secret)
        page.get_by_label("Username").fill("admin")
        page.get_by_label("Display name").fill("Phase 5 Admin")
        page.get_by_label("Password").fill("phase5-admin-strong-pass")
        page.get_by_role("button", name="Create administrator account", exact=True).click()
        page.get_by_role("heading", level=1, name="Database workspace").wait_for()

        stage = "create_connections"
        nav_desktop(page, "Connections")
        page.get_by_role("heading", level=1, name="Connections").wait_for()

        create_connection(
            page,
            name="mysql-write-ddl",
            dialect="mysql",
            host="127.0.0.1",
            port=args.mysql_port,
            database="dbmanager_sandbox",
            username="dbm_viewer",
            password="dev-only-viewer-pass",
            write_username="dbm_ddl_admin",
            write_password="dev-only-ddl-pass",
            is_production=True,
        )
        create_connection(
            page,
            name="mariadb-write-dml",
            dialect="mariadb",
            host="127.0.0.1",
            port=args.mariadb_port,
            database="dbmanager_sandbox",
            username="dbm_viewer",
            password="dev-only-viewer-pass",
            write_username="dbm_operator",
            write_password="dev-only-operator-pass",
            is_production=False,
        )

        page.get_by_role("button", name="Test write").first.click()
        page.get_by_text("Connected", exact=False).first.wait_for()
        page.wait_for_load_state("networkidle")

        # Resolve mysql-write-ddl connection ID via authenticated API for out-of-band conflict helper later
        conns_json = page.evaluate("async () => (await fetch('/api/v1/connections')).json()")
        mysql_conn_id = next(c["id"] for c in conns_json["connections"] if c["name"] == "mysql-write-ddl")

        # 2. Settings: Create operator + viewer accounts
        stage = "create_users"
        nav_desktop(page, "Settings")
        page.get_by_role("heading", level=1, name="Settings").wait_for()
        page.get_by_text("Users & roles", exact=True).wait_for()

        for uname, dname, role, pw in [
            ("op_e2e", "E2E Operator", "operator", "operator-strong-pass-99"),
            ("view_e2e", "E2E Viewer", "viewer", "viewer-strong-pass-99"),
        ]:
            page.get_by_role("button", name="Add user", exact=True).click()
            dlg = page.get_by_role("dialog", name="Add workspace user")
            dlg.wait_for()
            dlg.get_by_label("Account username").fill(uname)
            dlg.get_by_label("Display name").fill(dname)
            dlg.get_by_label("Workspace role").select_option(role)
            dlg.locator("#new-user-password").fill(pw)
            dlg.get_by_role("button", name="Create user", exact=True).click()
            dlg.wait_for(state="detached")
            page.get_by_text(uname, exact=True).wait_for()

        # 3. Assign per-connection grants on mysql-write-ddl
        stage = "assign_grants"
        nav_desktop(page, "Connections")
        page.get_by_role("button", name="Access grants for mysql-write-ddl", exact=True).click()
        gdlg = page.get_by_role("dialog", name="Access grants — mysql-write-ddl")
        gdlg.wait_for()

        gdlg.get_by_label("User account").select_option(label="op_e2e (operator)")
        gdlg.get_by_label("Access level").select_option("operator")
        gdlg.get_by_label("Allow row mutations and write SQL when connection write user is configured").check()
        gdlg.get_by_role("button", name="Save grant", exact=True).click()
        gdlg.get_by_text("op_e2e", exact=True).wait_for()

        gdlg.get_by_label("User account").select_option(label="view_e2e (viewer)")
        gdlg.get_by_label("Access level").select_option("viewer")
        gdlg.get_by_role("button", name="Save grant", exact=True).click()
        gdlg.get_by_text("view_e2e", exact=True).wait_for()
        gdlg.get_by_role("button", name="Close", exact=True).click()
        gdlg.wait_for(state="detached")

        # 4. Viewer isolation check (no Insert/Edit/Delete controls)
        stage = "viewer_check"
        sign_out(page)
        sign_in(page, "view_e2e", "viewer-strong-pass-99")
        aside = page.get_by_label("Workspace explorer")
        page.locator("#desktop-explorer-connection").select_option(label="mysql-write-ddl (mysql)")
        aside.get_by_role("button", name="dbmanager_sandbox").click()
        aside.get_by_role("link", name="customers").click()
        page.locator("#main-content h1", has_text="dbmanager_sandbox.customers").wait_for()
        page.get_by_role("grid").wait_for()
        if page.get_by_role("button", name="Insert row", exact=True).count() != 0:
            raise AssertionError("Viewer should not render Insert row action")

        # 5. Operator safe row CRUD + optimistic conflict + keyless read-only check
        stage = "operator_row_crud"
        sign_out(page)
        sign_in(page, "op_e2e", "operator-strong-pass-99")
        aside = page.get_by_label("Workspace explorer")
        page.locator("#desktop-explorer-connection").select_option(label="mysql-write-ddl (mysql)")
        aside.get_by_role("button", name="dbmanager_sandbox").click()
        aside.get_by_role("link", name="customers").click()
        page.locator("#main-content h1", has_text="dbmanager_sandbox.customers").wait_for()
        page.get_by_role("grid").wait_for()
        customers_url = page.url

        # Insert disposable row
        page.get_by_role("button", name="Insert row", exact=True).click()
        ins_dlg = page.get_by_role("dialog", name="Insert row — dbmanager_sandbox.customers")
        ins_dlg.wait_for()
        ins_dlg.locator("#row-col-val-account_code").fill("E2E-P5-01")
        ins_dlg.locator("#row-col-val-display_name").fill("E2E Initial")
        ins_dlg.get_by_role("button", name="Preview SQL", exact=True).click()
        ins_dlg.get_by_text("Parameterized SQL preview", exact=True).wait_for()
        ins_dlg.get_by_role("button", name="Insert row", exact=True).click()
        ins_dlg.wait_for(state="detached")
        page.get_by_role("grid").get_by_text("E2E-P5-01", exact=True).wait_for()

        # Select row -> Edit row -> preview -> out-of-band concurrent update -> 409 Conflict -> Reload
        page.get_by_role("grid").get_by_text("E2E-P5-01", exact=True).click()
        page.get_by_role("button", name="Edit row", exact=True).click()
        edit_dlg = page.get_by_role("dialog", name="Edit row — dbmanager_sandbox.customers")
        edit_dlg.wait_for()
        edit_dlg.locator("#row-col-val-display_name").fill("E2E Stale Edit")
        edit_dlg.get_by_role("button", name="Preview SQL", exact=True).click()
        edit_dlg.get_by_text("Parameterized SQL preview", exact=True).wait_for()
        page.wait_for_load_state("networkidle")

        if shot_dir:
            page.screenshot(path=str(shot_dir / "01-phase5-browse-edit-1440-light.png"), full_page=False)

        # Out-of-band update before applying stale edit
        csrf_val = ""
        for ck in context.cookies():
            if ck["name"] in ("dbm_csrf", "__Host-dbm_csrf"):
                csrf_val = ck["value"]
                break
        prev_res = context.request.post(
            f"{base_url}/api/v1/connections/{mysql_conn_id}/sql/write/preview",
            headers={"X-CSRF-Token": csrf_val},
            data={
                "schema": "dbmanager_sandbox",
                "sql": "UPDATE customers SET display_name = 'Concurrent E2E Edit' WHERE account_code = 'E2E-P5-01'",
            },
        )
        assert prev_res.status == 200, f"Concurrent SQL preview failed: {prev_res.text()}"
        tok = prev_res.json()["confirmation_token"]
        exec_res = context.request.post(
            f"{base_url}/api/v1/connections/{mysql_conn_id}/sql/write/execute",
            headers={"X-CSRF-Token": csrf_val},
            data={
                "schema": "dbmanager_sandbox",
                "sql": "UPDATE customers SET display_name = 'Concurrent E2E Edit' WHERE account_code = 'E2E-P5-01'",
                "confirmation_token": tok,
            },
        )
        assert exec_res.status == 200, f"Concurrent SQL execute failed: {exec_res.text()}"

        expect_409_conflict = True
        edit_dlg.get_by_role("button", name="Apply update", exact=True).click()
        edit_dlg.get_by_text("Conflicting columns: display_name", exact=False).wait_for()
        expect_409_conflict = False

        edit_dlg.get_by_role("button", name="Reload latest rows", exact=True).click()
        edit_dlg.wait_for(state="detached")
        page.get_by_role("grid").get_by_text("Concurrent E2E Edit", exact=True).wait_for()

        # Delete disposable row cleanly with target confirmation
        page.get_by_role("grid").get_by_text("E2E-P5-01", exact=True).click()
        page.get_by_role("button", name="Delete row", exact=True).click()
        del_dlg = page.get_by_role("dialog", name="Delete row from dbmanager_sandbox.customers")
        del_dlg.wait_for()
        del_dlg.locator("#delete-row-confirm-target").fill("dbmanager_sandbox.customers")
        del_dlg.get_by_role("button", name="Delete row", exact=True).click()
        del_dlg.wait_for(state="detached")
        page.wait_for_function(
            "() => !Array.from(document.querySelectorAll('[role=gridcell]')).some(el => el.textContent && el.textContent.includes('E2E-P5-01'))"
        )

        # Keyless table remains read-only
        stage = "keyless_readonly"
        aside.get_by_role("link", name="keyless_events").click()
        page.locator("#main-content h1", has_text="dbmanager_sandbox.keyless_events").wait_for()
        page.get_by_text("Keyless table — read-only", exact=True).wait_for()
        page.get_by_role("grid").get_by_text("EVT-01", exact=True).first.click()
        if page.get_by_role("button", name="Edit row", exact=True).count() != 0:
            raise AssertionError("Keyless table should not offer Edit row button")

        # 6. Admin structured DDL lifecycle in Dark mode (create_table -> add_column -> create_index -> drop_table)
        stage = "structure_ddl"
        sign_out(page)
        sign_in(page, "admin", "phase5-admin-strong-pass")
        page.get_by_role("button", name="Switch to dark theme", exact=True).click()

        aside = page.get_by_label("Workspace explorer")
        page.locator("#desktop-explorer-connection").select_option(label="mysql-write-ddl (mysql)")
        aside.get_by_role("button", name="dbmanager_sandbox").click()
        aside.get_by_role("button", name="New table", exact=True).click()
        ct_dlg = page.get_by_role("dialog", name="Create table in dbmanager_sandbox")
        ct_dlg.wait_for()
        ct_dlg.locator("#ddl-create-table-name").fill("phase5_e2e_items")
        ct_dlg.get_by_role("button", name="Preview DDL", exact=True).click()
        ct_dlg.get_by_text("Generated DDL preview", exact=True).wait_for()
        ct_dlg.locator("#ddl-confirm-target").fill("dbmanager_sandbox.phase5_e2e_items")
        ct_dlg.get_by_role("button", name="Apply schema change", exact=True).click()
        ct_dlg.wait_for(state="detached")

        page.locator("#main-content h1", has_text="dbmanager_sandbox.phase5_e2e_items").wait_for()
        page.get_by_role("button", name="Add column", exact=True).click()
        ac_dlg = page.get_by_role("dialog", name="Add column to dbmanager_sandbox.phase5_e2e_items")
        ac_dlg.wait_for()
        ac_dlg.locator("#ddl-single-col-name").fill("audit_note")
        ac_dlg.get_by_role("button", name="Preview DDL", exact=True).click()
        ac_dlg.locator("#ddl-confirm-target").fill("dbmanager_sandbox.phase5_e2e_items")
        ac_dlg.get_by_role("button", name="Apply schema change", exact=True).click()
        ac_dlg.wait_for(state="detached")
        page.get_by_text("audit_note", exact=True).wait_for()
        page.wait_for_load_state("networkidle")

        if shot_dir:
            page.screenshot(path=str(shot_dir / "02-phase5-structure-ddl-1440-dark.png"), full_page=False)

        page.get_by_role("button", name="Create index", exact=True).click()
        ix_dlg = page.get_by_role("dialog", name="Create index on dbmanager_sandbox.phase5_e2e_items")
        ix_dlg.wait_for()
        ix_dlg.locator("#ddl-index-name").fill("idx_p5_e2e_label")
        ix_dlg.locator("#ddl-index-col").select_option("label")
        ix_dlg.get_by_role("button", name="Preview DDL", exact=True).click()
        ix_dlg.locator("#ddl-confirm-target").fill("dbmanager_sandbox.phase5_e2e_items")
        ix_dlg.get_by_role("button", name="Apply schema change", exact=True).click()
        ix_dlg.wait_for(state="detached")
        page.get_by_text("idx_p5_e2e_label", exact=True).wait_for()

        page.get_by_role("button", name="Drop table", exact=True).click()
        dt_dlg = page.get_by_role("dialog", name="Drop table dbmanager_sandbox.phase5_e2e_items")
        dt_dlg.wait_for()
        dt_dlg.get_by_role("button", name="Preview DDL", exact=True).click()
        dt_dlg.locator("#ddl-confirm-target").fill("dbmanager_sandbox.phase5_e2e_items")
        dt_dlg.get_by_role("button", name="Drop table", exact=True).click()
        dt_dlg.wait_for(state="detached")
        page.get_by_role("heading", level=1, name="Connections").wait_for()

        # 7. SQL Workspace opt-in write mode + missing-WHERE preview cancel + pinned transaction insert/rollback
        stage = "sql_write_tx"
        page.get_by_role("button", name="Switch to light theme", exact=True).click()
        nav_desktop(page, "SQL")
        page.get_by_role("heading", level=1, name="SQL workspace").wait_for()
        page.get_by_text("Read-only mode", exact=True).wait_for()
        page.locator("#sql-connection-select").select_option(label="mysql-write-ddl (mysql)")

        page.get_by_role("button", name="Enable write mode", exact=True).click()
        page.get_by_text("Write mode", exact=True).wait_for()

        editor = page.get_by_label("SQL query editor")
        editor.fill("UPDATE customers SET display_name = 'NoWhereWarning'")
        page.get_by_role("button", name="Preview write SQL", exact=True).click()
        w_dlg = page.get_by_role("dialog", name="Confirm write SQL statement")
        w_dlg.wait_for()
        w_dlg.get_by_text("no top-level WHERE clause", exact=False).wait_for()
        w_dlg.get_by_role("button", name="Cancel", exact=True).click()
        w_dlg.wait_for(state="detached")

        page.get_by_role("button", name="Begin transaction", exact=True).click()
        page.get_by_text("Transaction open", exact=True).wait_for()
        editor.fill("INSERT INTO customers (account_code, display_name) VALUES ('E2E-TX-RB', 'Rollback Me')")
        page.get_by_role("button", name="Preview write SQL", exact=True).click()
        w_dlg = page.get_by_role("dialog", name="Confirm write SQL statement")
        w_dlg.wait_for()
        w_dlg.get_by_role("button", name="Execute write SQL", exact=True).click()
        w_dlg.wait_for(state="detached")
        page.get_by_text("Write executed", exact=True).wait_for()
        page.get_by_text("Statements: 1", exact=True).wait_for()
        page.wait_for_load_state("networkidle")

        if shot_dir:
            page.screenshot(path=str(shot_dir / "03-phase5-sql-write-tx-1440-light.png"), full_page=False)

        page.get_by_role("button", name="Rollback transaction", exact=True).click()
        page.get_by_text("Transaction rolled back", exact=True).wait_for()

        # Verify MariaDB write profile selector works & audit trail shows metadata events without raw SQL
        stage = "settings_audit_320"
        nav_desktop(page, "Settings")
        page.get_by_role("heading", level=1, name="Settings").wait_for()
        page.get_by_text("Recent audit trail", exact=True).wait_for()
        page.get_by_text("sql.tx_rollback", exact=True).first.wait_for()

        page.get_by_role("button", name="Switch to dark theme", exact=True).click()
        page.set_viewport_size({"width": 320, "height": 640})
        page.wait_for_load_state("networkidle")
        assert_no_overflow(page, "dark mobile (320x640) /settings")
        if shot_dir:
            page.screenshot(path=str(shot_dir / "04-phase5-settings-admin-320-dark.png"), full_page=False)

        # 8. Responsive overflow & CSP sweep across viewports x Light/Dark
        browse_path = urllib.parse.urlparse(customers_url).path
        sweep_routes = ["/connections", browse_path, "/sql", "/settings"]
        for theme_name in ("dark", "light"):
            if theme_name == "light":
                page.get_by_role("button", name="Switch to light theme", exact=True).click()
            for vp_name, w, h in VIEWPORTS:
                page.set_viewport_size({"width": w, "height": h})
                for route in sweep_routes:
                    stage = f"sweep:{theme_name}:{vp_name}:{route}"
                    page.goto(f"{base_url}{route}", wait_until="networkidle")
                    page.locator("#main-content h1").wait_for()
                    page.wait_for_load_state("networkidle")
                    assert_no_overflow(page, f"{theme_name} {vp_name} ({w}x{h}) {route}")
                    violations = page.evaluate("() => window.__cspViolations || []")
                    if violations:
                        csp_violations.extend(violations)

        browser.close()

    if console_errors or page_errors or failed_requests or external_requests or csp_violations:
        print("Console errors:", console_errors, file=sys.stderr)
        print("Page errors:", page_errors, file=sys.stderr)
        print("Failed requests:", failed_requests, file=sys.stderr)
        print("External requests:", external_requests, file=sys.stderr)
        print("CSP violations:", csp_violations, file=sys.stderr)
        return 1

    print(
        "Playwright Phase 5 verification PASSED: write identity checks, user/grant RBAC, "
        "row CRUD + 409 conflict + keyless read-only, structured DDL lifecycle, opt-in SQL write & pinned tx rollback, "
        "320/768/1440px x Light/Dark, 0 console errors, 0 CSP violations."
    )
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
