"""Turn folders of screenshots into one GIF.

    python3 make-gif.py OUT.gif FRAMES_DIR [FRAMES_DIR...] [--width 880] [--colors 128]

Each folder holds PNGs named in capture order (scripts/record/capture.sh writes them). The
folders are played one after another. A frame lasts until the next screenshot was taken
(by file time, at most --max-hold seconds), and near-identical frames merge into one."""
import argparse
import glob
import os

from PIL import Image, ImageChops, ImageStat

ap = argparse.ArgumentParser()
ap.add_argument("out")
ap.add_argument("frames", nargs="+", help="folders of PNG screenshots, played in this order")
ap.add_argument("--width", type=int, default=880)
ap.add_argument("--colors", type=int, default=128)
ap.add_argument("--max-hold", type=float, default=2.5, help="longest a still frame is shown, in seconds")
ap.add_argument("--same", type=float, default=0.15, help="mean pixel difference below which frames merge")
a = ap.parse_args()


def shots(folder):
    """The folder's screenshots with how long each stays on screen."""
    paths = sorted(glob.glob(os.path.join(folder, "*.png")))
    if not paths:
        raise SystemExit(f"no frames in {folder}")
    times = [os.path.getmtime(p) for p in paths]
    gaps = [b - t for t, b in zip(times, times[1:])] + [a.max_hold]
    return zip(paths, gaps)


frames, durations, total = [], [], 0
for folder in a.frames:
    for path, gap in shots(folder):
        total += 1
        im = Image.open(path).convert("RGB")
        im = im.resize((a.width, round(im.height * a.width / im.width)), Image.LANCZOS)
        gap = min(gap, a.max_hold)
        if frames and im.size == frames[-1].size and \
                sum(ImageStat.Stat(ImageChops.difference(im, frames[-1])).mean) / 3 < a.same:
            durations[-1] = min(durations[-1] + gap, a.max_hold)
            continue
        frames.append(im)
        durations.append(max(gap, 0.06))

pal = [f.quantize(colors=a.colors, method=Image.Quantize.MEDIANCUT, dither=Image.Dither.NONE) for f in frames]
pal[0].save(a.out, save_all=True, append_images=pal[1:], duration=[round(d * 1000) for d in durations],
            loop=0, optimize=True, disposal=1)
print(f"{a.out}: {len(frames)} frames from {total} screenshots, {sum(durations):.1f}s, "
      f"{os.path.getsize(a.out) / 1e6:.2f} MB")
