//! Progress compare mode: two versions of one camera side by side, under a
//! wipe, or as a per-pixel difference. The pixel work (downloading both
//! textures, scaling B to A, the diff) runs on a worker thread through
//! [`compute_pair`]; the main thread only wraps the result in cairo surfaces
//! and draws them, so a pair of 4K stills never stalls the UI.

use gtk4::prelude::*;
use gtk4::{cairo, gdk};
use std::cell::RefCell;
use std::rc::Rc;

/// How the detail view shows the camera's stills.
#[derive(Clone, Copy, Debug, Default, PartialEq, Eq)]
pub enum CompareMode {
    /// One version at a time (the classic view).
    #[default]
    Single,
    SideBySide,
    Wipe,
    Difference,
}

impl CompareMode {
    pub const ALL: [CompareMode; 4] = [
        CompareMode::Single,
        CompareMode::SideBySide,
        CompareMode::Wipe,
        CompareMode::Difference,
    ];

    pub fn label(self) -> &'static str {
        match self {
            CompareMode::Single => "Single",
            CompareMode::SideBySide => "Side by side",
            CompareMode::Wipe => "Wipe",
            CompareMode::Difference => "Difference",
        }
    }

    /// Wipe and Difference draw A and B in one box, B scaled to A.
    pub fn is_overlay(self) -> bool {
        matches!(self, CompareMode::Wipe | CompareMode::Difference)
    }
}

/// How the Difference mode colours the delta.
#[derive(Clone, Copy, Debug, Default, PartialEq, Eq)]
pub enum DiffStyle {
    /// |A − B| per channel, amplified: the "negative of what changed".
    #[default]
    Delta,
    /// Changed pixels tinted hot pink over a dimmed, grey B.
    Tint,
}

/// The diff and overlay surfaces are computed at most at this many pixels: a
/// 4K still is downscaled about 3× per side, still finer than the stage.
pub const DIFF_MAX_PIXELS: u64 = 1_000_000;

/// A channel must move more than this for a pixel to count as changed, so
/// JPEG noise doesn't read as change.
pub const CHANGE_THRESHOLD: u8 = 16;

/// Tint colour in cairo's native BGRA byte order (#ff2bd6).
const TINT_BGR: [f32; 3] = [214.0, 43.0, 255.0];

/// Scales `w`×`h` down to at most `max_pixels`, keeping the aspect ratio.
pub fn fit_within(w: u32, h: u32, max_pixels: u64) -> (u32, u32) {
    let (w, h) = (w.max(1), h.max(1));
    let px = u64::from(w) * u64::from(h);
    if px <= max_pixels {
        return (w, h);
    }
    let scale = (max_pixels as f64 / px as f64).sqrt();
    (
        ((f64::from(w) * scale).floor() as u32).max(1),
        ((f64::from(h) * scale).floor() as u32).max(1),
    )
}

/// The largest `iw`:`ih` rectangle centred in a `bw`×`bh` box: (x, y, w, h).
pub fn contain_rect(iw: f64, ih: f64, bw: f64, bh: f64) -> (f64, f64, f64, f64) {
    if iw <= 0.0 || ih <= 0.0 || bw <= 0.0 || bh <= 0.0 {
        return (0.0, 0.0, 0.0, 0.0);
    }
    let scale = (bw / iw).min(bh / ih);
    let (w, h) = (iw * scale, ih * scale);
    ((bw - w) / 2.0, (bh - h) / 2.0, w, h)
}

/// Resamples a 4-byte-per-pixel image to `dw`×`dh` (tightly packed), by box
/// averaging when shrinking and nearest pixel when growing.
pub fn resample_bgra(
    src: &[u8],
    sw: usize,
    sh: usize,
    stride: usize,
    dw: usize,
    dh: usize,
) -> Vec<u8> {
    let mut out = vec![0u8; dw * dh * 4];
    if sw == 0 || sh == 0 || dw == 0 || dh == 0 || src.len() < stride * (sh - 1) + sw * 4 {
        return out;
    }
    for dy in 0..dh {
        let y0 = dy * sh / dh;
        let y1 = ((dy + 1) * sh / dh).max(y0 + 1).min(sh);
        for dx in 0..dw {
            let x0 = dx * sw / dw;
            let x1 = ((dx + 1) * sw / dw).max(x0 + 1).min(sw);
            let mut acc = [0u32; 4];
            for y in y0..y1 {
                let row = &src[y * stride..];
                for x in x0..x1 {
                    let p = &row[x * 4..x * 4 + 4];
                    for c in 0..4 {
                        acc[c] += u32::from(p[c]);
                    }
                }
            }
            let n = ((y1 - y0) * (x1 - x0)) as u32;
            let o = (dy * dw + dx) * 4;
            for c in 0..4 {
                out[o + c] = ((acc[c] + n / 2) / n) as u8;
            }
        }
    }
    out
}

/// |a − b| per colour channel (opaque), and the fraction of pixels where any
/// channel moved more than [`CHANGE_THRESHOLD`].
pub fn abs_diff(a: &[u8], b: &[u8]) -> (Vec<u8>, f64) {
    let len = a.len().min(b.len()) / 4 * 4;
    let mut out = vec![0u8; len];
    let mut changed = 0usize;
    for i in (0..len).step_by(4) {
        let mut moved = false;
        for c in 0..3 {
            let d = a[i + c].abs_diff(b[i + c]);
            out[i + c] = d;
            moved |= d > CHANGE_THRESHOLD;
        }
        out[i + 3] = 255;
        changed += usize::from(moved);
    }
    let pixels = len / 4;
    let frac = if pixels == 0 {
        0.0
    } else {
        changed as f64 / pixels as f64
    };
    (out, frac)
}

/// Colours a diff for display: `Delta` amplifies it by `gain`; `Tint` lays
/// the amplified change, in hot pink, over B dimmed to grey.
pub fn style_diff(diff: &[u8], b: &[u8], style: DiffStyle, gain: u32) -> Vec<u8> {
    let len = diff.len().min(b.len()) / 4 * 4;
    let mut out = vec![0u8; len];
    let gain = gain.max(1);
    for i in (0..len).step_by(4) {
        match style {
            DiffStyle::Delta => {
                for c in 0..3 {
                    out[i + c] = (u32::from(diff[i + c]) * gain).min(255) as u8;
                }
            }
            DiffStyle::Tint => {
                let luma = 0.114 * f32::from(b[i])
                    + 0.587 * f32::from(b[i + 1])
                    + 0.299 * f32::from(b[i + 2]);
                let grey = luma * 0.35;
                let m = diff[i].max(diff[i + 1]).max(diff[i + 2]);
                let t = ((u32::from(m) * gain).min(255) as f32) / 255.0;
                for c in 0..3 {
                    out[i + c] = (grey * (1.0 - t) + TINT_BGR[c] * t).round() as u8;
                }
            }
        }
        out[i + 3] = 255;
    }
    out
}

/// A pair's pixels, at A's (downscaled) size, made off the main thread.
pub struct PairPixels {
    pub width: usize,
    pub height: usize,
    pub a: Vec<u8>,
    /// B, stretched to A's size.
    pub b: Vec<u8>,
    pub diff: Vec<u8>,
    pub changed: f64,
}

fn texture_pixels(tex: &gdk::Texture) -> (Vec<u8>, usize, usize, usize) {
    let (w, h) = (tex.width().max(0) as usize, tex.height().max(0) as usize);
    let stride = w * 4;
    let mut buf = vec![0u8; stride * h];
    if w > 0 && h > 0 {
        // Default memory format: premultiplied BGRA on little-endian, which
        // is cairo's ARGB32.
        tex.download(&mut buf, stride);
    }
    (buf, w, h, stride)
}

/// Downloads both stills, scales them to A's size capped at
/// [`DIFF_MAX_PIXELS`] (B is stretched to A) and diffs them. Run it on a
/// worker thread: `gdk::Texture` is `Send`.
pub fn compute_pair(a: &gdk::Texture, b: &gdk::Texture) -> PairPixels {
    let (pa, aw, ah, astride) = texture_pixels(a);
    let (pb, bw, bh, bstride) = texture_pixels(b);
    let (w, h) = fit_within(aw as u32, ah as u32, DIFF_MAX_PIXELS);
    let (w, h) = (w as usize, h as usize);
    let a_px = resample_bgra(&pa, aw, ah, astride, w, h);
    drop(pa);
    let b_px = resample_bgra(&pb, bw, bh, bstride, w, h);
    drop(pb);
    let (diff, changed) = abs_diff(&a_px, &b_px);
    PairPixels {
        width: w,
        height: h,
        a: a_px,
        b: b_px,
        diff,
        changed,
    }
}

/// A computed pair, ready to draw.
pub struct ComparePair {
    pub width: usize,
    pub height: usize,
    a: cairo::ImageSurface,
    b: cairo::ImageSurface,
    b_px: Vec<u8>,
    diff_px: Vec<u8>,
    pub changed: f64,
}

fn surface(px: Vec<u8>, w: usize, h: usize) -> Option<cairo::ImageSurface> {
    cairo::ImageSurface::create_for_data(
        px,
        cairo::Format::ARgb32,
        w as i32,
        h as i32,
        (w * 4) as i32,
    )
    .ok()
}

impl ComparePair {
    pub fn from_pixels(p: PairPixels) -> Option<ComparePair> {
        let b_px = p.b.clone();
        Some(ComparePair {
            width: p.width,
            height: p.height,
            a: surface(p.a, p.width, p.height)?,
            b: surface(p.b, p.width, p.height)?,
            b_px,
            diff_px: p.diff,
            changed: p.changed,
        })
    }
}

/// What the overlay drawing area shows.
pub struct CompareDraw {
    pub mode: CompareMode,
    pub pair: Option<Rc<ComparePair>>,
    /// Wipe split, 0..=1 from the left: A left of it, B right.
    pub wipe: f64,
    pub style: DiffStyle,
    pub gain: u32,
    /// The styled diff for (pair, style, gain), rebuilt when one changes.
    styled: Option<(Rc<ComparePair>, DiffStyle, u32, cairo::ImageSurface)>,
}

impl Default for CompareDraw {
    fn default() -> Self {
        CompareDraw {
            mode: CompareMode::Single,
            pair: None,
            wipe: 0.5,
            style: DiffStyle::Delta,
            gain: 4,
            styled: None,
        }
    }
}

impl CompareDraw {
    fn styled_surface(&mut self) -> Option<cairo::ImageSurface> {
        let pair = self.pair.clone()?;
        if let Some((p, s, g, surf)) = &self.styled {
            if Rc::ptr_eq(p, &pair) && *s == self.style && *g == self.gain {
                return Some(surf.clone());
            }
        }
        let px = style_diff(&pair.diff_px, &pair.b_px, self.style, self.gain);
        let surf = surface(px, pair.width, pair.height)?;
        self.styled = Some((pair, self.style, self.gain, surf.clone()));
        Some(surf)
    }
}

fn paint_scaled(cr: &cairo::Context, s: &cairo::ImageSurface, rect: (f64, f64, f64, f64)) {
    let (x, y, w, h) = rect;
    let (sw, sh) = (f64::from(s.width()), f64::from(s.height()));
    if sw <= 0.0 || sh <= 0.0 || w <= 0.0 || h <= 0.0 {
        return;
    }
    cr.save().ok();
    cr.rectangle(x, y, w, h);
    cr.clip();
    cr.translate(x, y);
    cr.scale(w / sw, h / sh);
    if cr.set_source_surface(s, 0.0, 0.0).is_ok() {
        cr.source().set_filter(cairo::Filter::Good);
        cr.paint().ok();
    }
    cr.restore().ok();
}

/// The box the pair is drawn in, inside a `bw`×`bh` area.
pub fn pair_rect(state: &CompareDraw, bw: f64, bh: f64) -> Option<(f64, f64, f64, f64)> {
    let pair = state.pair.as_ref()?;
    Some(contain_rect(pair.width as f64, pair.height as f64, bw, bh))
}

/// Draws the overlay modes; Single and SideBySide use plain pictures.
pub fn draw(state: &RefCell<CompareDraw>, cr: &cairo::Context, bw: i32, bh: i32) {
    let (bw, bh) = (f64::from(bw), f64::from(bh));
    cr.set_source_rgb(0.0, 0.0, 0.0);
    cr.paint().ok();
    let mut st = state.borrow_mut();
    let Some(rect) = pair_rect(&st, bw, bh) else {
        return;
    };
    let Some(pair) = st.pair.clone() else { return };
    match st.mode {
        CompareMode::Wipe => {
            paint_scaled(cr, &pair.a, rect);
            let split = rect.0 + rect.2 * st.wipe.clamp(0.0, 1.0);
            cr.save().ok();
            cr.rectangle(split, rect.1, rect.0 + rect.2 - split, rect.3);
            cr.clip();
            paint_scaled(cr, &pair.b, rect);
            cr.restore().ok();
            // Divider and grip.
            cr.set_source_rgba(0.0, 0.0, 0.0, 0.6);
            cr.rectangle(split - 2.0, rect.1, 4.0, rect.3);
            cr.fill().ok();
            cr.set_source_rgb(1.0, 1.0, 1.0);
            cr.rectangle(split - 1.0, rect.1, 2.0, rect.3);
            cr.fill().ok();
            let cy = rect.1 + rect.3 / 2.0;
            cr.arc(split, cy, 14.0, 0.0, std::f64::consts::TAU);
            cr.set_source_rgba(0.0, 0.0, 0.0, 0.65);
            cr.fill_preserve().ok();
            cr.set_source_rgb(1.0, 1.0, 1.0);
            cr.set_line_width(2.0);
            cr.stroke().ok();
            for dir in [-1.0, 1.0] {
                cr.move_to(split + dir * 4.0, cy - 5.0);
                cr.line_to(split + dir * 9.0, cy);
                cr.line_to(split + dir * 4.0, cy + 5.0);
            }
            cr.stroke().ok();
        }
        CompareMode::Difference => {
            if let Some(s) = st.styled_surface() {
                paint_scaled(cr, &s, rect);
            }
        }
        CompareMode::Single | CompareMode::SideBySide => {}
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn fit_within_keeps_small_and_shrinks_4k() {
        assert_eq!(fit_within(1280, 720, DIFF_MAX_PIXELS), (1280, 720));
        let (w, h) = fit_within(3840, 2160, DIFF_MAX_PIXELS);
        assert!(u64::from(w) * u64::from(h) <= DIFF_MAX_PIXELS);
        assert!((f64::from(w) / f64::from(h) - 16.0 / 9.0).abs() < 0.01);
        assert_eq!(fit_within(0, 0, 10), (1, 1));
    }

    #[test]
    fn contain_rect_letterboxes() {
        assert_eq!(
            contain_rect(16.0, 9.0, 160.0, 90.0),
            (0.0, 0.0, 160.0, 90.0)
        );
        assert_eq!(contain_rect(1.0, 1.0, 160.0, 90.0), (35.0, 0.0, 90.0, 90.0));
        assert_eq!(contain_rect(0.0, 1.0, 1.0, 1.0), (0.0, 0.0, 0.0, 0.0));
    }

    #[test]
    fn resample_averages_down_and_repeats_up() {
        // 2×1 → 1×1 averages; 1×1 → 2×2 repeats.
        let src = [0, 0, 0, 255, 100, 200, 50, 255];
        assert_eq!(resample_bgra(&src, 2, 1, 8, 1, 1), vec![50, 100, 25, 255]);
        let one = [9, 8, 7, 255];
        assert_eq!(resample_bgra(&one, 1, 1, 4, 2, 2), [9, 8, 7, 255].repeat(4));
        // Honors a padded stride.
        let padded = [1, 2, 3, 4, 0, 0, 0, 0, 5, 6, 7, 8, 0, 0, 0, 0];
        assert_eq!(
            resample_bgra(&padded, 1, 2, 8, 1, 2),
            vec![1, 2, 3, 4, 5, 6, 7, 8]
        );
    }

    #[test]
    fn abs_diff_counts_changed_pixels() {
        let a = [10, 20, 30, 255, 100, 100, 100, 255];
        let b = [12, 18, 30, 0, 200, 50, 100, 255];
        let (d, changed) = abs_diff(&a, &b);
        assert_eq!(d, vec![2, 2, 0, 255, 100, 50, 0, 255]);
        assert!((changed - 0.5).abs() < f64::EPSILON);
        assert_eq!(abs_diff(&a, &a).1, 0.0);
    }

    #[test]
    fn style_diff_amplifies_and_tints() {
        let diff = [10, 0, 200, 255];
        let b = [0, 0, 0, 255];
        assert_eq!(
            style_diff(&diff, &b, DiffStyle::Delta, 4),
            vec![40, 0, 255, 255]
        );
        // No change over black: stays black; full change: the tint colour.
        assert_eq!(
            style_diff(&[0, 0, 0, 255], &b, DiffStyle::Tint, 8),
            vec![0, 0, 0, 255]
        );
        assert_eq!(
            style_diff(&[255, 0, 0, 255], &b, DiffStyle::Tint, 1),
            vec![214, 43, 255, 255]
        );
    }

    #[test]
    fn only_wipe_and_difference_overlay() {
        let overlay: Vec<_> = CompareMode::ALL.iter().map(|m| m.is_overlay()).collect();
        assert_eq!(overlay, [false, false, true, true]);
    }
}
