import * as React from "react";
import {
  observeElementRect,
  type Rect,
  type Virtualizer,
} from "@tanstack/react-virtual";

export const FALLBACK_VIEWPORT_RECT: Rect = { width: 1200, height: 480 };

export function observeGridViewportRect(
  instance: Virtualizer<HTMLDivElement, Element>,
  cb: (rect: Rect) => void,
) {
  return observeElementRect(instance, (rect) => {
    if (rect.width === 0 && rect.height === 0) {
      cb(FALLBACK_VIEWPORT_RECT);
      return;
    }
    cb(rect);
  });
}

export interface VirtualBoxMetrics {
  width?: string;
  height?: string;
  minWidth?: string;
  transform?: string;
}

/**
 * Applies dynamic virtualizer box sizing and positioning via CSSOM properties
 * without emitting inline style attributes blocked by strict `style-src 'self'` CSP.
 */
export function useVirtualBoxMetrics<T extends HTMLElement>(
  ref: React.RefObject<T | null>,
  metrics: VirtualBoxMetrics,
) {
  React.useLayoutEffect(() => {
    const el = ref.current;
    if (!el) {
      return;
    }
    if (metrics.width !== undefined) {
      el.style.width = metrics.width;
    }
    if (metrics.height !== undefined) {
      el.style.height = metrics.height;
    }
    if (metrics.minWidth !== undefined) {
      el.style.minWidth = metrics.minWidth;
    }
    if (metrics.transform !== undefined) {
      el.style.transform = metrics.transform;
    }
  }, [ref, metrics.width, metrics.height, metrics.minWidth, metrics.transform]);
}
