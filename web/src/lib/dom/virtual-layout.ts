import * as React from "react";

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
