FROM ghcr.io/laude-institute/t-bench/python-3-13:latest
WORKDIR /app
RUN pip install --no-cache-dir pillow==11.0.0 && mkdir -p /app/photos \
 && python3 -c "from PIL import Image;Image.new('RGB',(64,48),(30,144,255)).save('/app/photos/beach.png');Image.new('RGB',(64,48),(34,139,34)).save('/app/photos/forest.png')" \
 && python3 -c "import os;open('/app/photos/city.png','wb').write(b'\x89PNG\r\n\x1a\n'+os.urandom(4096))"
