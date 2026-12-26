"""Builds the Steam store and library art in steam-release/art from in-game captures and our logo.

Run from veloverse/ inside `nix develop`:

    python3 scripts/steam_art.py            # build every file, check them, write the contact sheet
    python3 scripts/steam_art.py --only small_capsule
    python3 scripts/steam_art.py --check    # only check the files already there

To use new captures, save them over the ones in steam-release/captures under the same names and
run it again. LAYOUTS holds each file's own framing: `focus` is the point of the capture, in
fractions of its size, that lands on `at` in the picture, and `span` is how much of the capture's
width the picture shows. Every length in a layout is a fraction too, so a capture of any size works.
"""

import argparse
import os
import sys
from dataclasses import dataclass

import numpy as np
from PIL import Image, ImageDraw, ImageFilter, ImageFont, ImageOps

HERE = os.path.dirname(os.path.abspath(__file__))
RELEASE = os.path.join(HERE, "..", "steam-release")
CAPTURES = os.path.join(RELEASE, "captures")
ART = os.path.join(RELEASE, "art")
SHEET = os.path.join(RELEASE, "contact-sheet.jpg")
FONT = os.path.join(RELEASE, "fonts", "Fraunces-SemiBold.ttf")

TITLE = "Veloverse"
# docs/favicon.svg, and the title colour of the trailer.
TILE = (10, 14, 12)
CREAM = (243, 238, 228)
ORANGE = (232, 122, 61)
SCALE = 4  # the logo is drawn this many times too big, then shrunk, for clean edges


@dataclass(frozen=True)
class Lockup:
    """The title, and the V mark above it, beside it or left out."""

    centre: tuple[float, float]  # of the whole lockup, in fractions of the picture
    width: float  # of the title, as a fraction of the picture's width
    mark: str = "above"  # above, beside or none
    weight: float = 0.0  # thickens the letters by this fraction of the title's width, for small art
    sign: float = 0.0  # the mark's height over the title's; 0 is the usual size for its place


@dataclass(frozen=True)
class Shade:
    """A soft dark area behind the title: an ellipse, in fractions of the picture."""

    centre: tuple[float, float]
    radius: tuple[float, float]
    strength: float


@dataclass(frozen=True)
class Layout:
    file: str
    size: tuple[int, int]
    label: str
    capture: str = ""
    focus: tuple[float, float] = (0.5, 0.5)
    at: tuple[float, float] = (0.5, 0.5)
    span: float = 1.0
    mirror: bool = False
    lockup: Lockup | None = None
    shades: tuple[Shade, ...] = ()
    haze: float = 0.0  # dehaze: lowers the black-point floor lifted by mist
    shadows: float = 0.0  # gamma-lifts the darkest shadows without washing out highlights
    gain: float = 1.0  # exposure
    contrast: float = 1.0
    warm: float = 0.0  # warms sunlit midtones and highlights
    colour: float = 1.0
    seen_at: tuple[int, int] | None = None  # the size Steam shows it, for the contact sheet
    also_at: tuple[int, int] | None = None  # a second display size for the contact sheet
    kind: str = "art"  # art, logo or icon


LUMA = np.array([0.2126, 0.7152, 0.0722], dtype=np.float32)

BRIDGE_GRADE = dict(haze=0.07, shadows=0.12, gain=1.36, contrast=1.2, warm=0.085, colour=1.14)
VALLEY_GRADE = dict(shadows=0.7, gain=1.18, contrast=1.18, colour=1.12)

LAYOUTS = (
    Layout(
        "header_capsule.png",
        (920, 430),
        "Header capsule",
        capture="vael-bridge.jpg",
        focus=(0.5, 1.0),
        at=(0.5, 1.0),
        lockup=Lockup((0.5, 0.27), 0.9, "none", weight=0.002),
        shades=(Shade((0.5, 0.27), (0.75, 0.42), 0.4),),
        seen_at=(460, 215),
        also_at=(231, 108),
        **BRIDGE_GRADE,
    ),
    Layout(
        "small_capsule.png",
        (462, 174),
        "Small capsule",
        capture="vael-bridge.jpg",
        focus=(0.5, 0.0),
        at=(0.5, 0.0),
        span=0.9,
        lockup=Lockup((0.5, 0.5), 0.92, "none", weight=0.003),
        shades=(Shade((0.5, 0.5), (0.8, 0.7), 0.4),),
        seen_at=(231, 87),
        **BRIDGE_GRADE,
    ),
    Layout(
        "main_capsule.png",
        (1232, 706),
        "Main capsule",
        capture="vael-bridge.jpg",
        focus=(1.0, 1.0),
        at=(1.0, 1.0),
        span=0.981,
        lockup=Lockup((0.5, 0.21), 0.975, "none", weight=0.003),
        shades=(Shade((0.5, 0.23), (0.75, 0.38), 0.36),),
        seen_at=(616, 353),
        **BRIDGE_GRADE,
    ),
    Layout(
        "vertical_capsule.png",
        (748, 896),
        "Vertical capsule",
        capture="vael-valley.jpg",
        focus=(0.495, 0.5),
        span=0.469,
        lockup=Lockup((0.5, 0.24), 0.9, weight=0.001),
        shades=(Shade((0.5, 0.24), (0.8, 0.36), 0.4),),
        seen_at=(374, 448),
        **VALLEY_GRADE,
    ),
    Layout(
        "library_capsule.png",
        (600, 900),
        "Library capsule",
        capture="vael-valley.jpg",
        focus=(0.497, 0.5),
        span=0.375,
        lockup=Lockup((0.5, 0.22), 0.93, sign=1.6),
        shades=(Shade((0.5, 0.2), (0.8, 0.33), 0.42),),
        seen_at=(300, 450),
        also_at=(150, 225),
        **VALLEY_GRADE,
    ),
    Layout(
        "library_header.png",
        (920, 430),
        "Library header",
        capture="vael-bridge.jpg",
        focus=(0.5, 1.0),
        at=(0.5, 1.0),
        lockup=Lockup((0.5, 0.27), 0.9, "none", weight=0.002),
        shades=(Shade((0.5, 0.27), (0.75, 0.42), 0.4),),
        seen_at=(460, 215),
        also_at=(231, 108),
        **BRIDGE_GRADE,
    ),
    Layout(
        "library_hero.png",
        (3840, 1240),
        "Library hero",
        capture="vael-valley-hero.jpg",
        focus=(0.5, 1.0),
        at=(0.5, 1.0),
        **VALLEY_GRADE,
    ),
    # Steam tints this blue, fades its edges and covers the middle with the page. Without it,
    # Steam uses a screenshot, HUD and all.
    Layout(
        "page_background.png",
        (1438, 810),
        "Page background",
        capture="vael-valley-hero.jpg",
        span=0.998,
        **VALLEY_GRADE,
    ),
    Layout("library_logo.png", (1280, 720), "Library logo", kind="logo"),
    Layout("shortcut_icon.png", (256, 256), "Shortcut icon", kind="icon"),
    Layout("app_icon.jpg", (184, 184), "App icon", kind="icon"),
)


def draw_mark(height, tile=False):
    """The V mark, `height` pixels tall: the whole favicon with its tile, or only the V and dot."""
    # Favicon units: the tile is 64 square; the strokes and dot span 12.75..51.25 by 14..50.25.
    left, top, right, bottom = (0, 0, 64, 64) if tile else (12.75, 14.0, 51.25, 50.25)
    unit = height * SCALE / (bottom - top)
    size = (round((right - left) * unit), round((bottom - top) * unit))
    image = Image.new("RGBA", size, (*CREAM, 0))
    draw = ImageDraw.Draw(image)

    def at(x, y):
        return ((x - left) * unit, (y - top) * unit)

    def disc(x, y, r, colour):
        draw.ellipse((*at(x - r, y - r), *at(x + r, y + r)), fill=(*colour, 255))

    if tile:
        draw.rounded_rectangle((0, 0, size[0] - 1, size[1] - 1), 16 * unit, fill=(*TILE, 255))
    for x in (16, 48):  # each stroke from (x, 19) down to (32, 47), 6.5 wide with round ends
        long = np.hypot(32 - x, 28)
        across = 3.25 * 28 / long, 3.25 * (x - 32) / long
        ends = [(x, 19, 1), (32, 47, 1), (32, 47, -1), (x, 19, -1)]
        corners = [at(a + s * across[0], b + s * across[1]) for a, b, s in ends]
        draw.polygon(corners, fill=(*CREAM, 255))
        disc(x, 19, 3.25, CREAM)
    disc(32, 47, 3.25, CREAM)
    disc(32, 19, 5, ORANGE)
    return shrink(image, (round(size[0] / SCALE), round(size[1] / SCALE)))


def shrink(image, size):
    """Resizes an RGBA picture without its clear pixels' colour bleeding into the edges."""
    pre = image.convert("RGBa").resize(size, Image.Resampling.LANCZOS)
    return pre.convert("RGBA")


def draw_title(width, weight=0.0):
    """The title in the trailer's serif, `width` pixels wide, cut to its ink."""
    stroke = round(weight * width * SCALE)
    font = ImageFont.truetype(FONT, 400)
    box = font.getbbox(TITLE)
    font = ImageFont.truetype(FONT, (400 * width * SCALE - 800 * stroke) / (box[2] - box[0]))
    box = font.getbbox(TITLE, stroke_width=stroke)
    image = Image.new("RGBA", (box[2] - box[0], box[3] - box[1]), (*CREAM, 0))
    ImageDraw.Draw(image).text(
        (-box[0], -box[1]), TITLE, font=font, fill=(*CREAM, 255), stroke_width=stroke
    )
    return shrink(image, (round(width), round(image.height / SCALE)))


def draw_lockup(width, mark, weight=0.0, sign_scale=0.0):
    """The title `width` pixels wide with its mark, on clear."""
    title = draw_title(width, weight)
    if mark == "none":
        return title
    if mark == "beside":
        sign = draw_mark(title.height * (sign_scale or 1.05))
        gap = round(title.height * 0.42)
        image = Image.new("RGBA", (sign.width + gap + title.width, sign.height), (*CREAM, 0))
        image.alpha_composite(sign, (0, 0))
        image.alpha_composite(title, (sign.width + gap, (sign.height - title.height) // 2))
        return image
    sign = draw_mark(title.height * (sign_scale or 1.25))
    gap = round(title.height * 0.42)
    image = Image.new("RGBA", (title.width, sign.height + gap + title.height), (*CREAM, 0))
    image.alpha_composite(sign, ((title.width - sign.width) // 2, 0))
    image.alpha_composite(title, (0, sign.height + gap))
    return image


def frame(layout):
    """The capture, framed and graded for one layout."""
    width, height = layout.size
    source = Image.open(os.path.join(CAPTURES, layout.capture)).convert("RGB")
    if layout.mirror:
        source = ImageOps.mirror(source)
    wide = source.width * layout.span
    tall = wide * height / width
    left = layout.focus[0] * source.width - layout.at[0] * wide
    top = layout.focus[1] * source.height - layout.at[1] * tall
    if left < -1 or top < -1 or left + wide > source.width + 1 or top + tall > source.height + 1:
        raise ValueError(f"{layout.file}: the frame leaves its capture {layout.capture}")
    box = (
        max(left, 0),
        max(top, 0),
        min(left + wide, source.width),
        min(top + tall, source.height),
    )
    image = source.resize(layout.size, Image.Resampling.LANCZOS, box=box)
    # Shrinking softens; put the edge back before the grade.
    image = image.filter(ImageFilter.UnsharpMask(radius=0.8, percent=60, threshold=2))
    pixels = np.asarray(image, dtype=np.float32) / 255
    if layout.haze:
        pixels = np.clip((pixels - layout.haze) / (1 - layout.haze), 0, 1)
    if layout.shadows:
        lum = (pixels @ LUMA)[..., None]
        exponent = 1 / (1 + layout.shadows * (1 - lum) ** 2)
        pixels = np.where(pixels > 0, pixels**exponent, 0)
    pixels = 1 - (1 - np.clip(pixels, 0, 1)) ** layout.gain
    # An S-curve about middle grey, so contrast never clips.
    curve = pixels * pixels * (3 - 2 * pixels)
    pixels += (curve - pixels) * (layout.contrast - 1)
    if layout.warm:
        lum = (pixels @ LUMA)[..., None]
        weight = 0.4 + 0.6 * lum
        tint = np.array([1 + layout.warm, 1 + layout.warm * 0.18, 1 - layout.warm], np.float32)
        pixels = pixels * (1 + weight * (tint - 1))
    grey = (pixels @ LUMA)[..., None]
    pixels = grey + (pixels - grey) * layout.colour
    ys, xs = np.mgrid[0:height, 0:width].astype(np.float32)
    for shade in layout.shades:
        dx = (xs / width - shade.centre[0]) / shade.radius[0]
        dy = (ys / height - shade.centre[1]) / shade.radius[1]
        pixels *= (1 - shade.strength * np.exp(-(dx * dx + dy * dy)))[..., None]
    return Image.fromarray(np.uint8(np.clip(pixels, 0, 1) * 255 + 0.5))


def place_lockup(image, lockup):
    """Puts the title on, over a soft shadow of itself."""
    art = draw_lockup(lockup.width * image.width, lockup.mark, lockup.weight, lockup.sign)
    left = round(lockup.centre[0] * image.width - art.width / 2)
    top = round(lockup.centre[1] * image.height - art.height / 2)
    if min(left, top) < 0 or left + art.width > image.width or top + art.height > image.height:
        raise ValueError("the title leaves the picture")
    layer = Image.new("RGBA", image.size, (0, 0, 0, 0))
    layer.alpha_composite(art, (left, top))
    ink = layer.getchannel("A")
    out = image.convert("RGBA")
    title_height = lockup.width * image.width * 0.2
    for blur, strength in ((title_height * 0.45, 0.6), (max(1.0, title_height * 0.07), 0.5)):
        soft = ink.filter(ImageFilter.GaussianBlur(blur)).point(lambda a, s=strength: int(a * s))
        shadow = Image.new("RGBA", image.size, (6, 10, 14, 0))
        shadow.putalpha(soft)
        out.alpha_composite(shadow)
    out.alpha_composite(layer)
    return out.convert("RGB")


def build_logo(size):
    """The logo Steam lays over the library hero: clear, and filling the width."""
    width, height = size
    art = draw_lockup(width * 0.94, "above", 0.001)
    image = Image.new("RGBA", size, (*CREAM, 0))
    image.alpha_composite(art, ((width - art.width) // 2, (height - art.height) // 2))
    return image


def build(layout):
    if layout.kind == "logo":
        image = build_logo(layout.size)
    elif layout.kind == "icon":
        image = draw_mark(layout.size[1], tile=True)
        if layout.file.endswith(".jpg"):  # no transparency: the tile's colour fills the corners
            flat = Image.new("RGB", layout.size, TILE)
            flat.paste(image, mask=image.getchannel("A"))
            image = flat
    else:
        image = frame(layout)
        if layout.lockup:
            image = place_lockup(image, layout.lockup)
    path = os.path.join(ART, layout.file)
    options = {"quality": 95, "subsampling": 0} if path.endswith(".jpg") else {"optimize": True}
    image.save(path, **options)
    print(f"built {layout.file} {image.width}x{image.height} {os.path.getsize(path) // 1024} KB")


def problems(layout, folder=ART):
    """What is wrong with one built file: size, format or transparency."""
    path = os.path.join(folder, layout.file)
    if not os.path.exists(path):
        return [f"{layout.file}: missing"]
    found = []
    with Image.open(path) as image:
        image.load()
        want = "JPEG" if layout.file.endswith(".jpg") else "PNG"
        if image.format != want:
            found.append(f"{layout.file}: is {image.format}, not {want}")
        if image.size != layout.size:
            found.append(f"{layout.file}: is {image.size}, not {layout.size}")
        clear = "A" in image.getbands() and image.getchannel("A").getextrema()[0] == 0
        solid = "A" not in image.getbands() or image.getchannel("A").getextrema()[0] == 255
        if (layout.kind == "logo" or layout.file == "shortcut_icon.png") and not clear:
            found.append(f"{layout.file}: has no clear pixels")
        if layout.kind == "art" and not solid:
            found.append(f"{layout.file}: has see-through pixels")
    return found


def contact_sheet():
    """Every file on one page, with the capsules also at the size Steam shows them."""
    margin, line, page = 40, 34, 2000
    label = ImageFont.truetype(FONT, 22)
    sheet = Image.new("RGB", (page, 6000), (38, 42, 46))
    draw = ImageDraw.Draw(sheet)
    x = y = margin
    row = 0
    items = []
    for layout in LAYOUTS:
        with Image.open(os.path.join(ART, layout.file)) as opened:
            image = opened.convert("RGBA")
        name = f"{layout.label} {layout.size[0]}x{layout.size[1]}"
        fit = min(1, (page - 2 * margin) / image.width, 640 / image.height)
        if layout.kind == "art" and layout.size[0] > 2000:
            fit = (page - 2 * margin) / image.width
        items.append((name, shrink(image, (round(image.width * fit), round(image.height * fit)))))
        for extra in (layout.seen_at, layout.also_at):
            if extra:
                seen = f"at {extra[0]}x{extra[1]}"
                items.append((seen, shrink(image, extra)))
    for name, image in items:
        if x + image.width > page - margin:
            x, y, row = margin, y + row + line + margin, 0
        draw.text((x, y), name, font=label, fill=CREAM)
        sheet.paste(image, (x, y + line), image)
        x += max(image.width, round(label.getlength(name))) + margin
        row = max(row, image.height)
    sheet.crop((0, 0, page, y + row + line + margin)).save(SHEET, quality=90)
    print(f"contact sheet {SHEET}")


def main():
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("--check", action="store_true", help="only check the files already built")
    parser.add_argument("--only", help="build the one file with this name, without its extension")
    args = parser.parse_args()
    if not args.check:
        os.makedirs(ART, exist_ok=True)
        for layout in LAYOUTS:
            if args.only in (None, os.path.splitext(layout.file)[0]):
                build(layout)
    found = [problem for layout in LAYOUTS for problem in problems(layout)]
    for problem in found:
        print(problem, file=sys.stderr)
    if found:
        return 1
    print(f"all {len(LAYOUTS)} files have the right size, format and transparency")
    if not args.check:
        contact_sheet()
    return 0


if __name__ == "__main__":
    sys.exit(main())
