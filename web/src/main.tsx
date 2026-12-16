import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { App } from "@/app/App";
import { applyThemePreference, readStoredThemePreference } from "@/lib/theme";
import "@/index.css";

// Apply stored theme before first mount using the single `.dark` mechanism.
applyThemePreference(readStoredThemePreference());

const rootElement = document.getElementById("root");
if (!rootElement) {
  throw new Error("Root element #root was not found");
}

createRoot(rootElement).render(
  <StrictMode>
    <App />
  </StrictMode>,
);
