#!/usr/bin/env python3
"""Exercise CSV transfers and the jobs workspace in an authenticated browser."""

from __future__ import annotations

import argparse
import csv
from pathlib import Path
import sys

from playwright.sync_api import expect, sync_playwright

from phase5_verify import VIEWPORTS, assert_no_overflow, create_connection, nav_desktop


def choose_target(dialog, table: str) -> None:
    dialog.get_by_label("Connection", exact=True).select_option(label="Phase 6 transfers")
    dialog.get_by_label("Schema", exact=True).select_option(label="dbmanager_sandbox")
    dialog.get_by_label("Table", exact=True).select_option(label=table)


def verify_dialog_keyboard(page, trigger, name: str) -> None:
    trigger.focus()
    page.keyboard.press("Enter")
    dialog = page.get_by_role("dialog", name=name)
    expect(dialog).to_be_visible()
    for direction in ("Tab", "Shift+Tab"):
        for _ in range(16):
            assert dialog.evaluate("(dialog) => dialog.contains(document.activeElement)")
            page.keyboard.press(direction)
    page.keyboard.press("Escape")
    expect(dialog).to_have_count(0)
    expect(trigger).to_be_focused()


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--base-url", required=True)
    parser.add_argument("--bootstrap-secret", required=True)
    parser.add_argument("--mysql-port", type=int, required=True)
    parser.add_argument("--mariadb-port", type=int, required=True)
    parser.add_argument("--screenshot-dir", default="")
    args = parser.parse_args()
    base_url = args.base_url.rstrip("/")
    screenshots = Path(args.screenshot_dir) if args.screenshot_dir else None
    if screenshots:
        screenshots.mkdir(parents=True, exist_ok=True)

    issues: list[str] = []
    with sync_playwright() as playwright:
        browser = playwright.chromium.launch(headless=True)
        context = browser.new_context(
            viewport={"width": 1440, "height": 900}, reduced_motion="reduce",
            accept_downloads=True,
        )
        page = context.new_page()
        page.on("console", lambda entry: issues.append(entry.text) if entry.type == "error" else None)
        page.on("pageerror", lambda err: issues.append(str(err)))
        page.on(
            "requestfailed",
            lambda req: issues.append(f"Failed {req.method} {req.url}: {req.failure}")
            if not ("/events" in req.url and req.failure == "net::ERR_ABORTED")
            else None,
        )

        def validate_response(response) -> None:
            if (
                response.status >= 400
                or not response.url.startswith((base_url + "/", "data:", "blob:"))
            ):
                issues.append(f"{response.status} {response.url}")

        page.on("response", validate_response)
        page.add_init_script(
            """window.jobCSP = [];
            document.addEventListener('securitypolicyviolation', (event) => {
              window.jobCSP.push(event.violatedDirective + ' ' + event.blockedURI);
            });"""
        )
        page.goto(base_url + "/jobs")
        expect(page.get_by_role("heading", name="Initial administrator setup")).to_be_visible()
        page.get_by_label("Bootstrap secret").fill(args.bootstrap_secret)
        page.get_by_label("Username").fill("admin")
        page.get_by_label("Display name").fill("Phase 6 Admin")
        page.get_by_label("Password").fill("phase6-browser-admin-password")
        page.get_by_role("button", name="Create administrator account").click()

        nav_desktop(page, "Connections")
        create_connection(
            page,
            name="Phase 6 transfers",
            dialect="mysql",
            host="127.0.0.1",
            port=args.mysql_port,
            database="dbmanager_sandbox",
            username="dbm_viewer",
            password="dev-only-viewer-pass",
            write_username="dbm_operator",
            write_password="dev-only-operator-pass",
        )
        nav_desktop(page, "Jobs")
        expect(page.get_by_role("heading", level=1, name="Background jobs")).to_be_visible()
        expect(page.locator("main")).to_be_focused()
        new_export = page.get_by_role("button", name="New export")
        new_import = page.get_by_role("button", name="New import")
        verify_dialog_keyboard(page, new_export, "Export table")
        verify_dialog_keyboard(page, new_import, "Import CSV")

        new_export.click()
        export = page.get_by_role("dialog", name="Export table")
        choose_target(export, "customers")
        export.get_by_role("button", name="Queue export").press("Enter")
        expect(export).to_have_count(0)
        download_link = page.get_by_role("link", name="Download export")
        expect(download_link).to_be_visible(timeout=15000)
        with page.expect_download() as info:
            download_link.press("Enter")
        download = info.value
        assert download.suggested_filename.endswith(".csv")
        with download.path().open(encoding="utf-8", newline="") as stream:
            rows = list(csv.reader(stream))
        assert "account_code" in rows[0] and any("ACCT-1001" in row for row in rows[1:])

        new_import.click()
        importing = page.get_by_role("dialog", name="Import CSV")
        choose_target(importing, "audit log 2026")
        importing.get_by_label("CSV file").set_input_files({
            "name": "transfer.csv",
            "mimeType": "text/csv",
            "buffer": '"event label"\n"Phase 6 browser transfer"\n'.encode(),
        })
        importing.get_by_role("button", name="Preview CSV").press("Enter")
        expect(importing.get_by_text("Phase 6 browser transfer", exact=True)).to_be_visible()
        if screenshots:
            page.screenshot(path=str(screenshots / "phase6-import-preview.png"))
        importing.get_by_role("button", name="Queue import").press("Enter")
        expect(importing).to_have_count(0)
        expect(page.get_by_text("Completed", exact=True)).to_have_count(2, timeout=15000)

        page.reload()
        expect(page.get_by_text("Completed", exact=True)).to_have_count(2)
        nav_desktop(page, "Connections")
        page.go_back()
        expect(page.get_by_role("heading", name="Background jobs")).to_be_visible()
        page.go_forward()
        expect(page.get_by_role("heading", name="Connections")).to_be_visible()
        nav_desktop(page, "Jobs")

        for theme in ("light", "dark"):
            if theme == "dark":
                page.get_by_role("button", name="Switch to dark theme").click()
            for viewport, width, height in VIEWPORTS:
                page.set_viewport_size({"width": width, "height": height})
                assert_no_overflow(page, f"jobs {viewport} {theme}")
                new_export.click()
                expect(export).to_be_visible()
                assert_no_overflow(page, f"export dialog {viewport} {theme}")
                page.keyboard.press("Escape")
                new_import.click()
                expect(importing).to_be_visible()
                assert_no_overflow(page, f"import dialog {viewport} {theme}")
                page.keyboard.press("Escape")
                if screenshots:
                    page.screenshot(path=str(screenshots / f"phase6-jobs-{viewport}-{theme}.png"))
        page.set_viewport_size({"width": 640, "height": 900})
        zoom_width = page.evaluate("""() => {
            document.body.style.zoom = "2";
            return document.body.clientWidth;
        }""")
        assert zoom_width == 320, f"200% CSS zoom yielded {zoom_width} logical pixels"
        assert_no_overflow(page, "jobs at 200% CSS zoom")
        new_import.click()
        expect(importing).to_be_visible()
        assert_no_overflow(page, "import dialog at 200% CSS zoom")
        page.keyboard.press("Escape")
        page.evaluate('document.body.style.removeProperty("zoom")')
        issues.extend(page.evaluate("window.jobCSP"))
        browser.close()

    if issues:
        print("\n".join(issues), file=sys.stderr)
        return 1
    print("Phase 6 Chromium passed: export, file download, import preview and commit, reload, back/forward, keyboard focus and dialog traversal, 3 viewports × 2 themes, 200% CSS zoom, no unexpected HTTP, console, or CSP errors.")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
