//! Bounded LRU cache for decoded GTK textures plus a bounded failed-fetch
//! cooldown / missing-file tombstone table.

use super::{IMAGE_MISSING, IMAGE_RETRY_COOLDOWN};
use gtk4::gdk;
use gtk4::prelude::TextureExt;
use std::collections::HashMap;
use std::hash::Hash;
use std::time::Instant;

/// Maximum decoded pixel bytes retained in memory across all cached textures.
/// A 1920x1080 RGBA texture is ~8 MiB, so 64 MiB holds ~8 full-HD originals or
/// many smaller Progress thumbnails while preventing unbounded RSS growth.
pub(crate) const IMAGE_CACHE_MAX_BYTES: usize = 64 * 1024 * 1024;
/// Maximum number of decoded textures retained even when images are tiny.
pub(crate) const IMAGE_CACHE_MAX_ENTRIES: usize = 256;
/// Maximum number of failed-fetch cooldown / 404 tombstone entries retained.
pub(crate) const IMAGE_FAILED_MAX_ENTRIES: usize = 512;

#[derive(Clone)]
struct LruEntry<V> {
    value: V,
    bytes: usize,
    last_used: u64,
}

/// Pure, display-independent bounded LRU cache enforcing both a byte budget and
/// an entry cap. Entries larger than `max_bytes` are not retained so a single
/// huge image cannot evict the entire cache or breach the budget.
pub(crate) struct BoundedLruCache<K, V> {
    entries: HashMap<K, LruEntry<V>>,
    total_bytes: usize,
    max_bytes: usize,
    max_entries: usize,
    clock: u64,
}

impl<K: Eq + Hash + Clone, V: Clone> BoundedLruCache<K, V> {
    pub(crate) fn new(max_bytes: usize, max_entries: usize) -> Self {
        Self {
            entries: HashMap::new(),
            total_bytes: 0,
            max_bytes,
            max_entries,
            clock: 0,
        }
    }

    fn tick(&mut self) -> u64 {
        self.clock = self.clock.wrapping_add(1);
        self.clock
    }

    pub(crate) fn get(&mut self, key: &K) -> Option<V> {
        let now = self.tick();
        let entry = self.entries.get_mut(key)?;
        entry.last_used = now;
        Some(entry.value.clone())
    }

    /// Inserts `value` accounting for `bytes`. Returns `true` if the entry was
    /// stored, or `false` if it exceeded the cache limits and was skipped.
    pub(crate) fn insert(&mut self, key: K, value: V, bytes: usize) -> bool {
        if let Some(old) = self.entries.remove(&key) {
            self.total_bytes = self.total_bytes.saturating_sub(old.bytes);
        }
        if self.max_entries == 0 || bytes > self.max_bytes {
            return false;
        }
        while self.entries.len() >= self.max_entries
            || self.total_bytes.saturating_add(bytes) > self.max_bytes
        {
            if !self.evict_oldest() {
                break;
            }
        }
        let now = self.tick();
        self.total_bytes = self.total_bytes.saturating_add(bytes);
        self.entries.insert(
            key,
            LruEntry {
                value,
                bytes,
                last_used: now,
            },
        );
        true
    }

    fn evict_oldest(&mut self) -> bool {
        let oldest = self
            .entries
            .iter()
            .min_by_key(|(_, entry)| entry.last_used)
            .map(|(k, _)| k.clone());
        let Some(key) = oldest else {
            return false;
        };
        if let Some(removed) = self.entries.remove(&key) {
            self.total_bytes = self.total_bytes.saturating_sub(removed.bytes);
        }
        true
    }

    pub(crate) fn retain(&mut self, mut keep: impl FnMut(&K) -> bool) {
        let mut total = 0usize;
        self.entries.retain(|k, entry| {
            let kept = keep(k);
            if kept {
                total = total.saturating_add(entry.bytes);
            }
            kept
        });
        self.total_bytes = total;
    }

    pub(crate) fn clear(&mut self) {
        self.entries.clear();
        self.total_bytes = 0;
    }

    #[cfg(test)]
    pub(crate) fn len(&self) -> usize {
        self.entries.len()
    }

    #[cfg(test)]
    pub(crate) fn total_bytes(&self) -> usize {
        self.total_bytes
    }
}

#[derive(Clone, Copy)]
struct FailedImage {
    message: &'static str,
    failed_at: Instant,
}

#[derive(Clone)]
pub(crate) enum ImageLookup {
    Loaded(gdk::Texture),
    Failed { message: &'static str },
}

/// Estimates uncompressed RGBA/BGRA memory held by a decoded `gdk::Texture`.
pub(crate) fn estimate_texture_bytes(tex: &gdk::Texture) -> usize {
    let w = tex.width().max(0) as usize;
    let h = tex.height().max(0) as usize;
    w.saturating_mul(h).saturating_mul(4)
}

/// Unified image cache shared by Progress and Ticket Info views.
pub(crate) struct ImageCache {
    textures: BoundedLruCache<String, gdk::Texture>,
    failed: HashMap<String, FailedImage>,
    max_failed: usize,
}

impl Default for ImageCache {
    fn default() -> Self {
        Self::new(
            IMAGE_CACHE_MAX_BYTES,
            IMAGE_CACHE_MAX_ENTRIES,
            IMAGE_FAILED_MAX_ENTRIES,
        )
    }
}

impl ImageCache {
    pub(crate) fn new(max_bytes: usize, max_entries: usize, max_failed: usize) -> Self {
        Self {
            textures: BoundedLruCache::new(max_bytes, max_entries),
            failed: HashMap::new(),
            max_failed,
        }
    }

    pub(crate) fn get(&mut self, path: &str, now: Instant) -> Option<ImageLookup> {
        let key = path.to_string();
        if let Some(tex) = self.textures.get(&key) {
            return Some(ImageLookup::Loaded(tex));
        }
        if let Some(entry) = self.failed.get(path).copied() {
            if now.saturating_duration_since(entry.failed_at) < IMAGE_RETRY_COOLDOWN {
                return Some(ImageLookup::Failed {
                    message: entry.message,
                });
            }
            // Expired transient failures are evicted on lookup; keep 404
            // tombstones until forgotten or capped so missing stills stay hidden.
            if entry.message != IMAGE_MISSING {
                self.failed.remove(path);
            }
        }
        None
    }

    pub(crate) fn insert_texture(&mut self, path: String, tex: gdk::Texture) {
        self.failed.remove(&path);
        let bytes = estimate_texture_bytes(&tex);
        self.textures.insert(path, tex, bytes);
    }

    pub(crate) fn insert_failed(&mut self, path: String, message: &'static str, now: Instant) {
        if self.max_failed == 0 {
            return;
        }
        if self.failed.len() >= self.max_failed && !self.failed.contains_key(&path) {
            self.prune_failed(now);
        }
        self.failed.insert(
            path,
            FailedImage {
                message,
                failed_at: now,
            },
        );
    }

    fn prune_failed(&mut self, now: Instant) {
        self.failed.retain(|_, entry| {
            entry.message == IMAGE_MISSING
                || now.saturating_duration_since(entry.failed_at) < IMAGE_RETRY_COOLDOWN
        });
        while self.failed.len() >= self.max_failed {
            let oldest = self
                .failed
                .iter()
                .min_by_key(|(_, entry)| entry.failed_at)
                .map(|(k, _)| k.clone());
            let Some(key) = oldest else {
                break;
            };
            self.failed.remove(&key);
        }
    }

    pub(crate) fn is_missing(&self, attachment_base_path: &str) -> bool {
        self.failed.iter().any(|(cached_path, entry)| {
            let base = cached_path.split('?').next().unwrap_or(cached_path);
            base == attachment_base_path && entry.message == IMAGE_MISSING
        })
    }

    /// Drops cached textures and failure records for attachments at or after
    /// `index` under `prefix` (deleting one shifts later indices down).
    pub(crate) fn forget_attachments_from(&mut self, prefix: &str, index: usize) {
        let keep = |path: &String| {
            let base = path.split('?').next().unwrap_or(path);
            base.strip_prefix(prefix)
                .and_then(|n| n.parse::<usize>().ok())
                .is_none_or(|n| n < index)
        };
        self.textures.retain(keep);
        self.failed.retain(|path, _| keep(path));
    }

    pub(crate) fn clear(&mut self) {
        self.textures.clear();
        self.failed.clear();
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn lru_cache_evicts_oldest_under_byte_budget_and_tracks_get() {
        let mut cache = BoundedLruCache::new(100, 10);
        assert!(cache.insert("a".to_string(), 1u8, 40));
        assert!(cache.insert("b".to_string(), 2u8, 40));
        // Touch "a" so "b" becomes least recently used.
        assert_eq!(cache.get(&"a".to_string()), Some(1));
        assert!(cache.insert("c".to_string(), 3u8, 40));
        assert_eq!(cache.len(), 2);
        assert_eq!(cache.total_bytes(), 80);
        assert_eq!(cache.get(&"b".to_string()), None);
        assert_eq!(cache.get(&"a".to_string()), Some(1));
        assert_eq!(cache.get(&"c".to_string()), Some(3));
    }

    #[test]
    fn lru_cache_enforces_entry_cap_and_skips_oversized_entries() {
        let mut cache = BoundedLruCache::new(1000, 2);
        assert!(cache.insert("a".to_string(), 1u8, 10));
        assert!(cache.insert("b".to_string(), 2u8, 10));
        assert!(cache.insert("c".to_string(), 3u8, 10));
        assert_eq!(cache.len(), 2);
        assert_eq!(cache.get(&"a".to_string()), None);
        // Single entry larger than budget is skipped without wiping cache.
        assert!(!cache.insert("huge".to_string(), 9u8, 1001));
        assert_eq!(cache.len(), 2);
        assert_eq!(cache.get(&"b".to_string()), Some(2));
    }

    #[test]
    fn image_cache_bounds_failed_entries_and_forgets_shifted_indices() {
        let mut cache = ImageCache::new(1024, 8, 3);
        let t0 = Instant::now();
        cache.insert_failed(
            "/api/boards/1/files/s/attachments/0?w=160".into(),
            "err",
            t0,
        );
        cache.insert_failed(
            "/api/boards/1/files/s/attachments/1?w=160".into(),
            IMAGE_MISSING,
            t0 + std::time::Duration::from_secs(1),
        );
        cache.insert_failed(
            "/api/boards/1/files/s/attachments/2?w=160".into(),
            "err",
            t0 + std::time::Duration::from_secs(2),
        );
        assert!(cache.is_missing("/api/boards/1/files/s/attachments/1"));

        // Exceeding max_failed prunes expired transient entries first, keeping tombstones.
        let t_later = t0 + IMAGE_RETRY_COOLDOWN + std::time::Duration::from_secs(5);
        cache.insert_failed(
            "/api/boards/1/files/s/attachments/3?w=160".into(),
            "err",
            t_later,
        );
        assert!(cache.is_missing("/api/boards/1/files/s/attachments/1"));
        assert!(cache.failed.len() <= 3);

        // Deleting index 1 forgets 1 and above, keeping 0.
        cache.forget_attachments_from("/api/boards/1/files/s/attachments/", 1);
        assert!(!cache.is_missing("/api/boards/1/files/s/attachments/1"));
    }
}
