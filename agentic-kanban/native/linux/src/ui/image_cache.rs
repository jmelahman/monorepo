//! Bounded LRU cache for decoded GTK textures plus a bounded failed-fetch
//! cooldown / missing-file tombstone table.

use super::{IMAGE_MISSING, IMAGE_RETRY_COOLDOWN};
use gtk4::gdk;
use gtk4::prelude::TextureExt;
use std::collections::{HashMap, HashSet, VecDeque};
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
/// Maximum number of concurrent HTTP image fetches. Keeps socket usage far
/// below typical `ulimit -n = 1024` limits even on boards with 1,000+ cameras.
pub(crate) const IMAGE_MAX_CONCURRENT_FETCHES: usize = 8;

/// Result of enqueueing an image target in `ImageFetchQueue`.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub(crate) enum EnqueueOutcome {
    /// Joined an existing queued or active request for the same path.
    Joined,
    /// Added a new queued path; caller should pump the queue.
    Queued,
}

/// Pure, display-independent bounded fetch scheduler for image paths.
///
/// Deduplicates waiters by path, enforces `max_in_flight`, lets callers cancel
/// waiters for unloaded/rebound widgets, and prunes dead/stale waiters right
/// before starting each HTTP fetch.
pub(crate) struct ImageFetchQueue<T> {
    max_in_flight: usize,
    active: HashSet<String>,
    queued: VecDeque<String>,
    waiters: HashMap<String, Vec<T>>,
}

impl<T> Default for ImageFetchQueue<T> {
    fn default() -> Self {
        Self::new(IMAGE_MAX_CONCURRENT_FETCHES)
    }
}

impl<T> ImageFetchQueue<T> {
    pub(crate) fn new(max_in_flight: usize) -> Self {
        Self {
            max_in_flight: max_in_flight.max(1),
            active: HashSet::new(),
            queued: VecDeque::new(),
            waiters: HashMap::new(),
        }
    }

    pub(crate) fn enqueue(
        &mut self,
        path: String,
        target: T,
        mut is_alive: impl FnMut(&T) -> bool,
        mut is_same_target: impl FnMut(&T) -> bool,
    ) -> EnqueueOutcome {
        if let Some(list) = self.waiters.get_mut(&path) {
            list.retain(&mut is_alive);
            if !list.iter().any(&mut is_same_target) {
                list.push(target);
            }
            return EnqueueOutcome::Joined;
        }
        self.waiters.insert(path.clone(), vec![target]);
        self.queued.push_back(path);
        EnqueueOutcome::Queued
    }

    /// Removes waiters matching `matches` from `path`. If `path` is only queued
    /// (not yet active) and has no remaining waiters, drops it from the queue.
    pub(crate) fn cancel_waiter(&mut self, path: &str, mut matches: impl FnMut(&T) -> bool) {
        let remove_entry = match self.waiters.get_mut(path) {
            Some(list) => {
                list.retain(|w| !matches(w));
                list.is_empty() && !self.active.contains(path)
            }
            None => false,
        };
        if remove_entry {
            self.waiters.remove(path);
            self.queued.retain(|p| p != path);
        }
    }

    /// Pops the next runnable queued path if under `max_in_flight`. Calls
    /// `prune_live(path, waiters)` before dispatching each candidate so dead
    /// weak refs and stale widget-name mismatches are skipped without consuming
    /// concurrency slots or issuing network requests.
    pub(crate) fn pop_next_runnable(
        &mut self,
        mut prune_live: impl FnMut(&str, &mut Vec<T>),
    ) -> Option<String> {
        if self.active.len() >= self.max_in_flight {
            return None;
        }
        while let Some(path) = self.queued.pop_front() {
            let live = match self.waiters.get_mut(&path) {
                Some(list) => {
                    prune_live(&path, list);
                    !list.is_empty()
                }
                None => false,
            };
            if live {
                self.active.insert(path.clone());
                return Some(path);
            }
            self.waiters.remove(&path);
        }
        None
    }

    /// Marks an active fetch complete and returns its waiting targets.
    pub(crate) fn finish(&mut self, path: &str) -> Vec<T> {
        self.active.remove(path);
        self.waiters.remove(path).unwrap_or_default()
    }

    pub(crate) fn clear(&mut self) {
        self.active.clear();
        self.queued.clear();
        self.waiters.clear();
    }

    #[cfg(test)]
    pub(crate) fn active_len(&self) -> usize {
        self.active.len()
    }

    #[cfg(test)]
    pub(crate) fn queued_len(&self) -> usize {
        self.queued.len()
    }
}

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

    #[test]
    fn fetch_queue_enforces_concurrency_limit_and_deduplicates_paths() {
        let mut queue = ImageFetchQueue::new(2);
        for path in ["a", "b", "c"] {
            let outcome = queue.enqueue(path.to_string(), path.to_string(), |_| true, |_| false);
            assert_eq!(outcome, EnqueueOutcome::Queued);
        }
        // Joining an already-queued path does not queue a second fetch.
        assert_eq!(
            queue.enqueue("b".to_string(), "b-2".to_string(), |_| true, |w| w == "b-2",),
            EnqueueOutcome::Joined
        );
        // Joining with the same target is a no-op.
        assert_eq!(
            queue.enqueue("b".to_string(), "b-2".to_string(), |_| true, |w| w == "b-2",),
            EnqueueOutcome::Joined
        );
        assert_eq!(queue.queued_len(), 3);

        // Only `max_in_flight` (2) items can run concurrently.
        assert_eq!(queue.pop_next_runnable(|_, _| {}), Some("a".to_string()));
        assert_eq!(queue.pop_next_runnable(|_, _| {}), Some("b".to_string()));
        assert_eq!(queue.pop_next_runnable(|_, _| {}), None);
        assert_eq!(queue.active_len(), 2);
        assert_eq!(queue.queued_len(), 1);

        // Finishing "a" frees a slot so "c" can start; "b" still holds both waiters.
        assert_eq!(queue.finish("a"), vec!["a".to_string()]);
        assert_eq!(queue.pop_next_runnable(|_, _| {}), Some("c".to_string()));
        assert_eq!(queue.finish("b"), vec!["b".to_string(), "b-2".to_string()]);
        assert_eq!(queue.finish("c"), vec!["c".to_string()]);
        assert_eq!(queue.active_len(), 0);
        assert_eq!(queue.queued_len(), 0);
    }

    #[test]
    fn fetch_queue_skips_dead_or_stale_queued_requests_and_supports_cancel() {
        let mut queue = ImageFetchQueue::new(2);
        // "dead" has no live waiters when popped; "stale" has a mismatched waiter.
        queue.enqueue(
            "dead".to_string(),
            "dead-1".to_string(),
            |_| true,
            |_| false,
        );
        queue.enqueue(
            "stale".to_string(),
            "stale-1".to_string(),
            |_| true,
            |_| false,
        );
        queue.enqueue(
            "cancelled".to_string(),
            "cancel-1".to_string(),
            |_| true,
            |_| false,
        );
        queue.enqueue(
            "live".to_string(),
            "live-1".to_string(),
            |_| true,
            |_| false,
        );

        // Explicit cancel drops the queued entry immediately.
        queue.cancel_waiter("cancelled", |w| w == "cancel-1");
        assert_eq!(queue.queued_len(), 3);

        // Popping skips both "dead" and "stale" without consuming concurrency slots.
        let popped = queue.pop_next_runnable(|path, waiters| {
            waiters.retain(|_| !matches!(path, "dead" | "stale"));
        });
        assert_eq!(popped, Some("live".to_string()));
        assert_eq!(queue.active_len(), 1);
        assert_eq!(queue.queued_len(), 0);

        // Cancelling a waiter on an active path leaves the active slot intact
        // until finish() runs, and joining later reuses that active request.
        queue.cancel_waiter("live", |w| w == "live-1");
        assert_eq!(queue.active_len(), 1);
        assert_eq!(
            queue.enqueue(
                "live".to_string(),
                "live-2".to_string(),
                |_| true,
                |w| w == "live-2",
            ),
            EnqueueOutcome::Joined
        );
        assert_eq!(queue.finish("live"), vec!["live-2".to_string()]);
        assert_eq!(queue.active_len(), 0);
    }

    #[test]
    fn fetch_queue_clear_drops_active_and_queued_entries() {
        let mut queue = ImageFetchQueue::new(1);
        queue.enqueue("a".to_string(), "a".to_string(), |_| true, |_| false);
        queue.enqueue("b".to_string(), "b".to_string(), |_| true, |_| false);
        assert_eq!(queue.pop_next_runnable(|_, _| {}), Some("a".to_string()));
        queue.clear();
        assert_eq!(queue.active_len(), 0);
        assert_eq!(queue.queued_len(), 0);
        assert_eq!(queue.pop_next_runnable(|_, _| {}), None);
    }

    #[test]
    fn fetch_queue_prunes_dead_and_mismatched_picture_weak_refs() {
        use gtk4::glib::object::ObjectExt;
        use gtk4::prelude::WidgetExt;

        if std::env::var_os("DISPLAY").is_none() && std::env::var_os("WAYLAND_DISPLAY").is_none() {
            let require_display = std::env::var_os("KANBAN_REQUIRE_DISPLAY")
                .is_some_and(|v| !v.is_empty() && v != "0");
            assert!(
                !require_display,
                "GTK image queue test requires a display (KANBAN_REQUIRE_DISPLAY is set)"
            );
            return;
        }
        gtk4::test_synced(|| {
            let mut queue = ImageFetchQueue::new(2);
            let dead = gtk4::Picture::new();
            dead.set_widget_name("/api/dead");
            queue.enqueue(
                "/api/dead".to_string(),
                dead.downgrade(),
                |_| true,
                |_| false,
            );
            drop(dead);

            let rebound = gtk4::Picture::new();
            rebound.set_widget_name("/api/other");
            queue.enqueue(
                "/api/stale".to_string(),
                rebound.downgrade(),
                |_| true,
                |_| false,
            );

            let live = gtk4::Picture::new();
            live.set_widget_name("/api/live");
            queue.enqueue(
                "/api/live".to_string(),
                live.downgrade(),
                |_| true,
                |_| false,
            );

            let popped = queue.pop_next_runnable(|path, waiters| {
                waiters.retain(|w| w.upgrade().is_some_and(|pic| pic.widget_name() == path));
            });
            assert_eq!(popped, Some("/api/live".to_string()));
            assert_eq!(queue.active_len(), 1);
            assert_eq!(queue.queued_len(), 0);
        });
    }
}
