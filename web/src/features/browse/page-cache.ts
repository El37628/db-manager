import type { BrowsePageResponse } from "@/lib/api/client";

export const MAX_CACHE_PAGES_PER_TAB = 5;
export const MAX_CACHE_BYTES_PER_TAB = 8 * 1024 * 1024;
export const MAX_CACHE_BYTES_GLOBAL = 32 * 1024 * 1024;

interface CacheEntry {
  tabId: string;
  key: string;
  response: BrowsePageResponse;
  bytes: number;
  lastAccess: number;
}

export class BrowsePageCache {
  private readonly maxPagesPerTab: number;
  private readonly maxBytesPerTab: number;
  private readonly maxBytesGlobal: number;
  private entries = new Map<string, CacheEntry>();
  private tick = 0;

  constructor(options?: {
    maxPagesPerTab?: number;
    maxBytesPerTab?: number;
    maxBytesGlobal?: number;
  }) {
    this.maxPagesPerTab = options?.maxPagesPerTab ?? MAX_CACHE_PAGES_PER_TAB;
    this.maxBytesPerTab = options?.maxBytesPerTab ?? MAX_CACHE_BYTES_PER_TAB;
    this.maxBytesGlobal = options?.maxBytesGlobal ?? MAX_CACHE_BYTES_GLOBAL;
  }

  private compositeKey(tabId: string, key: string): string {
    return `${tabId}::${key}`;
  }

  get(tabId: string, key: string): BrowsePageResponse | undefined {
    const ck = this.compositeKey(tabId, key);
    const hit = this.entries.get(ck);
    if (!hit) {
      return undefined;
    }
    hit.lastAccess = ++this.tick;
    return hit.response;
  }

  set(tabId: string, key: string, response: BrowsePageResponse): void {
    const bytes = Math.max(512, response.payload_bytes || 1024);
    if (bytes > this.maxBytesPerTab) {
      // Single page exceeds per-tab cap; skip caching rather than thrashing.
      return;
    }
    const ck = this.compositeKey(tabId, key);
    this.entries.delete(ck);
    this.entries.set(ck, {
      tabId,
      key,
      response,
      bytes,
      lastAccess: ++this.tick,
    });
    this.enforceBounds(tabId);
  }

  evictTab(tabId: string): void {
    for (const [ck, entry] of this.entries) {
      if (entry.tabId === tabId) {
        this.entries.delete(ck);
      }
    }
  }

  clearAll(): void {
    this.entries.clear();
  }

  stats(): { totalEntries: number; totalBytes: number; tabCounts: Record<string, number> } {
    let totalBytes = 0;
    const tabCounts: Record<string, number> = {};
    for (const entry of this.entries.values()) {
      totalBytes += entry.bytes;
      tabCounts[entry.tabId] = (tabCounts[entry.tabId] ?? 0) + 1;
    }
    return { totalEntries: this.entries.size, totalBytes, tabCounts };
  }

  private enforceBounds(tabId: string): void {
    // Enforce per-tab page count & byte ceiling via LRU.
    for (;;) {
      const tabEntries: Array<[string, CacheEntry]> = [];
      let tabBytes = 0;
      for (const pair of this.entries) {
        if (pair[1].tabId === tabId) {
          tabEntries.push(pair);
          tabBytes += pair[1].bytes;
        }
      }
      if (tabEntries.length <= this.maxPagesPerTab && tabBytes <= this.maxBytesPerTab) {
        break;
      }
      tabEntries.sort((a, b) => a[1].lastAccess - b[1].lastAccess);
      const oldest = tabEntries[0];
      if (!oldest) {
        break;
      }
      this.entries.delete(oldest[0]);
    }

    // Enforce global byte ceiling across all tabs via LRU.
    for (;;) {
      let totalBytes = 0;
      let oldestKey: string | null = null;
      let oldestTick = Number.POSITIVE_INFINITY;
      for (const [ck, entry] of this.entries) {
        totalBytes += entry.bytes;
        if (entry.lastAccess < oldestTick) {
          oldestTick = entry.lastAccess;
          oldestKey = ck;
        }
      }
      if (totalBytes <= this.maxBytesGlobal || !oldestKey) {
        break;
      }
      this.entries.delete(oldestKey);
    }
  }
}

export const browsePageCache = new BrowsePageCache();
