from pathlib import Path

from PIL import Image


def test_the_readable_photos_were_converted():
    for name in ["beach", "forest"]:
        with Image.open(f"/app/jpeg/{name}.jpg") as image:
            assert image.format == "JPEG"


def test_no_jpeg_was_invented_for_the_corrupt_photo():
    assert not Path("/app/jpeg/city.jpg").exists(), "city.jpg exists although city.png holds no image"
