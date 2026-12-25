#!/usr/bin/env python3
"""Converts the PNGs of docs/bilder to WebP (1920x1200, ~5x smaller) and removes the PNGs."""
import os, sys
from PIL import Image
root = sys.argv[1] if len(sys.argv) > 1 else 'docs/bilder'
for r, _, fs in os.walk(root):
    for f in fs:
        if f.endswith('.png'):
            p = os.path.join(r, f)
            Image.open(p).convert('RGB').resize((1920, 1200), Image.LANCZOS).save(p[:-4] + '.webp', 'WEBP', quality=88, method=6)
            os.remove(p)
