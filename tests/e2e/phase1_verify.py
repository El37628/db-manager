#!/usr/bin/env python3
"""Headless Chromium verification for DB Manager Phase 1 UI & security boundaries."""

from __future__ import annotations

import argparse
import os
import sys
from pathlib import Path
from playwright.sync_api import sync_playwright

ROUTES = ["/", "/connections", "/sql", "/jobs", "/settings", "/unknown-view"]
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


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--base-url", default="http://127.0.0.1:18080")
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

    with sync_playwright() as p:
        browser = p.chromium.launch(headless=True)
        context = browser.new_context(viewport={"width": 1440, "height": 900})
        page = context.new_page()

        page.on(
            "console",
            lambda msg: console_errors.append(msg.text) if msg.type == "error" else None,
        )
        page.on("pageerror", lambda err: page_errors.append(str(err)))
        page.on(
            "requestfailed",
            lambda req: failed_requests.append(f"{req.method} {req.url}: {req.failure}"),
        )

        def on_response(resp):
            url = resp.url
            if not url.startswith(base_url) and not url.startswith("data:") and not url.startswith("blob:"):
                external_requests.append(f"{resp.status} {url}")
            if resp.status >= 400:
                failed_requests.append(f"HTTP {resp.status} {url}")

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

        # 1. Desktop Light initial check + font verification
        page.goto(f"{base_url}/", wait_until="networkidle")
        page.get_by_role("heading", level=1, name="Database workspace").wait_for()
        page.get_by_role("banner").get_by_text("Ready", exact=True).wait_for()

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
        print("Loaded font families:", sorted(font_info))
        if not any("IBM Plex Sans" in f for f in font_info):
            raise AssertionError(f"IBM Plex Sans did not load: {font_info}")
        if not any("JetBrains Mono" in f for f in font_info):
            raise AssertionError(f"JetBrains Mono did not load: {font_info}")

        if shot_dir:
            page.screenshot(path=str(shot_dir / "desktop-light.png"), full_page=False)

        # 2. Keyboard navigation checks on Desktop (1440x900)
        page.keyboard.press("Tab")
        active_text = page.evaluate("() => document.activeElement?.textContent?.trim() || ''")
        if active_text != "Skip to main content":
            raise AssertionError(f"First Tab focused {active_text!r}, expected 'Skip to main content'")

        workspace_tab = page.get_by_role("tab", name="Workspace")
        workspace_tab.focus()
        page.keyboard.press("ArrowRight")
        page.get_by_role("heading", level=1, name="Connections").wait_for()
        if page.title() != "Connections — DB Manager":
            raise AssertionError(f"Unexpected document.title after ArrowRight: {page.title()!r}")
        if page.get_by_role("tab", name="Connections").get_attribute("aria-selected") != "true":
            raise AssertionError("Connections tab did not become aria-selected=true")

        # 3. Sidebar filter & clear filter check
        filter_input = page.locator("#desktop-explorer-filter")
        filter_input.fill("nomatch")
        page.get_by_role("button", name="Clear filter").click()
        page.get_by_role("link", name="Settings").wait_for()

        # 4. Settings appearance & density radio checks + Dark mode toggle
        page.get_by_role("link", name="Settings").click()
        page.get_by_role("heading", level=1, name="Settings").wait_for()
        page.get_by_role("radio", name="Dark").check()
        if not page.evaluate("() => document.documentElement.classList.contains('dark')"):
            raise AssertionError("Dark class not applied on html")
        page.get_by_role("radio", name="Compact").check()
        if page.evaluate("() => document.querySelector('[data-density]')?.getAttribute('data-density')") != "compact":
            raise AssertionError("Compact density attribute not applied")

        page.goto(f"{base_url}/", wait_until="networkidle")
        page.get_by_role("heading", level=1, name="Database workspace").wait_for()
        if shot_dir:
            page.screenshot(path=str(shot_dir / "desktop-dark.png"), full_page=False)

        # 5. Sweep all routes across Desktop/Tablet/Mobile in Dark then Light
        for theme_name in ("dark", "light"):
            if theme_name == "light":
                page.get_by_role("button", name="Switch to light theme").click()
            for vp_name, w, h in VIEWPORTS:
                page.set_viewport_size({"width": w, "height": h})
                for route in ROUTES:
                    page.goto(f"{base_url}{route}", wait_until="networkidle")
                    page.locator("#main-content h1").wait_for()
                    assert_no_overflow(page, f"{theme_name} {vp_name} ({w}x{h}) {route}")
                    violations = page.evaluate("() => window.__cspViolations || []")
                    if violations:
                        csp_violations.extend(violations)

        # 6. Mobile drawer open + Escape focus restoration check at 320x640
        page.set_viewport_size({"width": 320, "height": 640})
        page.goto(f"{base_url}/", wait_until="networkidle")
        page.get_by_role("heading", level=1, name="Database workspace").wait_for()
        if shot_dir:
            page.screenshot(path=str(shot_dir / "mobile-320.png"), full_page=False)

        menu_btn = page.get_by_role("button", name="Open navigation menu")
        menu_btn.click()
        dialog = page.get_by_role("dialog", name="Workspace explorer")
        dialog.wait_for()
        close_btn = page.get_by_role("button", name="Close navigation menu")
        is_close_focused = page.evaluate("() => document.activeElement?.getAttribute('aria-label') === 'Close navigation menu'")
        if not is_close_focused:
            raise AssertionError("Focus did not move into mobile drawer close button on open")

        page.keyboard.press("Escape")
        dialog.wait_for(state="detached")
        restored = page.evaluate("() => document.activeElement?.getAttribute('aria-label') === 'Open navigation menu'")
        if not restored:
            raise AssertionError("Focus did not return to 'Open navigation menu' after Escape")

        browser.close()

    if console_errors or page_errors or failed_requests or external_requests or csp_violations:
        print("Console errors:", console_errors, file=sys.stderr)
        print("Page errors:", page_errors, file=sys.stderr)
        print("Failed requests:", failed_requests, file=sys.stderr)
        print("External requests:", external_requests, file=sys.stderr)
        print("CSP violations:", csp_violations, file=sys.stderr)
        return 1

    print(
        f"Playwright Chromium verification PASSED: {len(ROUTES)} routes x {len(VIEWPORTS)} viewports x 2 themes, "
        "0 console errors, 0 page errors, 0 failed requests, 0 external requests, 0 CSP violations."
    )
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
