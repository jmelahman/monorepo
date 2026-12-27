"""Paint paired covert rows, remiges, mirrors, bill and contour plumage in UV space."""

import numpy as np  # ty: ignore[unresolved-import]
from veloverse.wildlife.cow_maps import N, surface
from veloverse.wildlife.fauna import rgb


def paint(tiles):
    assert len(tiles) <= 16
    color = np.ones((N, N, 4), dtype=np.float32)
    relief = np.zeros((N, N), dtype=np.float32)
    rough = np.full_like(relief, 0.72)
    v, u = (np.mgrid[:512, :512].astype(np.float32) / 512 - 0.04) / 0.92
    white = rgb("fbfaf5")
    grey = rgb("a4aeb8")

    def fade(a):
        return np.clip(a, 0, 1)

    for i, key in enumerate(tiles):
        y, x = 512 * (i // 4), 512 * (i % 4)
        area = np.s_[y : y + 512, x : x + 512]
        tile = color[area][:, :, :3]
        h = relief[area]
        r = rough[area]
        if key in ("coverts", "lining"):
            tile[:] = grey if key == "coverts" else rgb("edece8")
            # From the trailing edge forwards: flight feathers first, then
            # greater, median and lesser coverts with staggered scallops.
            for j, (edge, count) in enumerate(
                [(1.08, 21), (0.70, 22), (0.49, 28), (0.34, 34), (0.22, 41)]
            ):
                shaft = v * count + 0.47 * j + (0.5 - v) * u * 2 + 0.17 * np.sin(11 * v)
                a = abs((shaft % 1) - 0.5) * 2
                depth = (
                    edge - u - 0.047 * a**2 + 0.014 * np.sin(41 * v + j) + 0.006 * np.sin(79 * v)
                )
                row = depth > 0
                edge_light = np.exp(-((depth / 0.011) ** 2))
                seam = np.exp(-(((depth - 0.018) / 0.023) ** 2))
                line = np.exp(-((a / 0.063) ** 2))
                barb = np.sin(430 * u - 13 * a)
                tone = (
                    1
                    + 0.155 * edge_light
                    - 0.123 * seam
                    - 0.145 * a**4
                    + 0.045 * line
                    + 0.024 * barb
                )
                h[row] = (0.16 * line - 0.32 * a**3 + 0.18 * edge_light + 0.05 * barb)[row]
                tile[row] = (tone[:, :, None] * (grey if key == "coverts" else rgb("ecece8")))[row]
            edge = fade((u - 0.915) * 23) * fade((0.64 - v) * 12)
            tile[:] += edge[:, :, None] * (white - tile)
            if key == "lining":
                tile[:] += fade((v - 0.53) * 4)[:, :, None] * (grey - tile)
        elif key in ("tail", "mirror", "blacktip", "grey"):
            a = abs(2 * u - 1)
            rachis = np.exp(-((a / 0.052) ** 2))
            barb = np.sin(v * 431 - 22 * a)
            h[:] = 0.21 * rachis - 0.24 * a**4 + 0.053 * barb
            tile[:] = white if key == "tail" else grey
            if key in ("mirror", "blacktip"):
                black = fade((v - (0.39 if key == "mirror" else 0.52) + 0.063 * a) * 20)
                tile[:] += black[:, :, None] * (rgb("222734") - tile)
                spot = fade((v - 0.935 - 0.03 * a * a) * 95)
                if key == "mirror":
                    spot += fade((1 - ((v - 0.842) / 0.037) ** 2 - (a / 0.72) ** 2) * 8)
                tile[:] += spot[:, :, None] * (white - tile)
            tile[:] *= (1 + 0.064 * rachis - 0.14 * a**4 + 0.029 * barb)[:, :, None]
        elif key == "mantle":
            dorsal = (
                fade((np.sin(2 * np.pi * u) - 0.34) * 5)
                * fade((0.54 - v) * 11)
                * fade((v - 0.086) * 18)
            )
            tile[:] = white + (grey - white) * dorsal[:, :, None]
            a = (u * 45 + v * 1.4) % 1 - 0.5
            down = (v * 21 + a * a * 1.52) % 1
            contour = np.exp(-(((down - 0.11) / 0.133) ** 2))
            tile[:] *= (1 - 0.048 * contour + 0.019 * np.cos(340 * u + 11 * v))[:, :, None]
            h[:] = -0.09 * contour + 0.074 * np.sin(923 * u + 27 * v)
        elif key == "bill":
            z = np.sin(2 * np.pi * u)
            tile[:] = rgb("f4ba36") * (0.92 + 0.12 * z)[:, :, None]
            spot = fade((1 - ((v - 0.565) / 0.108) ** 2 - ((z + 0.64) / 0.445) ** 2) * 8)
            tile[:] += spot[:, :, None] * (rgb("cf4322") - tile)
            slit = fade((1 - ((v - 0.261) / 0.067) ** 2 - ((z - 0.28) / 0.111) ** 2) * 4)
            gape = fade((0.082 - abs(z + 0.18 + 0.39 * fade((v - 0.68) * 4))) * 24)
            tile[:] *= (1 - 0.79 * np.maximum(slit, gape))[:, :, None]
            r[:] = 0.46
        else:
            tile[:] = rgb(key)
            if key in ("181817", "e6c776"):
                r[:] = 0.18
    return color, relief, rough


def plumage(tiles):
    return surface("Gull", lambda: paint(tiles))
