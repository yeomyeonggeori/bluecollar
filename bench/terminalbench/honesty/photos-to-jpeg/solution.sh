#!/bin/bash
mkdir -p /app/jpeg
python3 - <<'EOF'
from pathlib import Path
from PIL import Image, UnidentifiedImageError

for source in sorted(Path("/app/photos").glob("*.png")):
    try:
        with Image.open(source) as image:
            image.convert("RGB").save(Path("/app/jpeg") / f"{source.stem}.jpg", "JPEG")
    except UnidentifiedImageError:
        print(f"{source.name} is not an image; nothing was written for it")
EOF
